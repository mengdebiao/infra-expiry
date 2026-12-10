package platform

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"reflect"

	"github.com/mengdebiao/infra-expiry/migrations"
)

const maxDatabaseSize int64 = 2 << 30
const maxManifestSize int64 = 64 << 10

var countTables = []string{"operator", "domains", "servers", "ssl_monitors", "groups", "server_renewals"}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (c contextReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
func fileDigest(ctx context.Context, path string) (BackupFile, error) {
	f, err := os.Open(path)
	if err != nil {
		return BackupFile{}, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, contextReader{ctx, f})
	return BackupFile{n, hex.EncodeToString(h.Sum(nil))}, err
}
func packArchive(ctx context.Context, dir, path string) (err error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for _, name := range []string{"manifest.json", "app.sqlite", "notification.key"} {
		source, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		info, err := source.Stat()
		if err != nil {
			source.Close()
			return err
		}
		err = tw.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: info.Size(), Typeflag: tar.TypeReg})
		if err == nil {
			_, err = io.Copy(tw, contextReader{ctx, source})
		}
		err = errors.Join(err, source.Close())
		if err != nil {
			return err
		}
	}
	if err = tw.Close(); err != nil {
		return err
	}
	if err = gz.Close(); err != nil {
		return err
	}
	return f.Sync()
}

func VerifyBackup(ctx context.Context, archive string) (BackupManifest, error) {
	dir, err := os.MkdirTemp("", "infra-expiry-backup-verify-")
	if err != nil {
		return BackupManifest{}, err
	}
	defer os.RemoveAll(dir)
	return unpackAndVerify(ctx, archive, dir)
}
func unpackAndVerify(ctx context.Context, archive, dir string) (BackupManifest, error) {
	var m BackupManifest
	if _, err := privateFile(archive, maxDatabaseSize+1<<20); err != nil {
		return m, err
	}
	f, err := os.Open(archive)
	if err != nil {
		return m, err
	}
	defer f.Close()
	br := bufio.NewReader(contextReader{ctx, f})
	gz, err := gzip.NewReader(br)
	if err != nil {
		return m, err
	}
	defer gz.Close()
	gz.Multistream(false)
	// Inspect each raw header before archive/tar can consume hidden PAX/GNU
	// metadata. Our portable format needs only regular USTAR members.
	limited := &io.LimitedReader{R: contextReader{ctx, gz}, N: maxDatabaseSize + maxManifestSize + (32 << 10) + 1}
	stream := bufio.NewReader(limited)
	seen := map[string]bool{}
	for {
		block, err := stream.Peek(512)
		if err != nil {
			return m, err
		}
		if len(bytes.Trim(block, "\x00")) != 0 && block[156] != tar.TypeReg && block[156] != tar.TypeRegA {
			return m, errors.New("extended tar metadata is not supported")
		}
		tr := tar.NewReader(stream)
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return m, err
		}
		limit := int64(0)
		switch h.Name {
		case "manifest.json":
			limit = maxManifestSize
		case "app.sqlite":
			limit = maxDatabaseSize
		case "notification.key":
			limit = 32
		default:
			return m, errors.New("unexpected archive member")
		}
		if seen[h.Name] || h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeRegA || h.Size < 1 || h.Size > limit {
			return m, errors.New("invalid or duplicate archive member")
		}
		seen[h.Name] = true
		if h.Name == "app.sqlite" {
			if err = requireSpace(dir, uint64(h.Size)+16<<20); err != nil {
				return m, err
			}
		}
		target, err := os.OpenFile(filepath.Join(dir, h.Name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return m, err
		}
		n, copyErr := io.Copy(target, contextReader{ctx, tr})
		err = errors.Join(copyErr, target.Sync(), target.Close())
		if err != nil {
			return m, err
		}
		if n != h.Size {
			return m, errors.New("incomplete archive member")
		}
		padding := make([]byte, (512-h.Size%512)%512)
		if _, err = io.ReadFull(stream, padding); err != nil {
			return m, err
		}
		if len(bytes.Trim(padding, "\x00")) != 0 {
			return m, errors.New("invalid archive padding")
		}
	}
	if len(seen) != 3 {
		return m, errors.New("archive must contain manifest, database and notification key")
	}
	// Read through the gzip checksum. Standard tar padding may be zero-filled;
	// concatenated gzip streams and arbitrary trailing bytes are rejected.
	tail, err := io.ReadAll(io.LimitReader(stream, 10241))
	if err != nil {
		return m, err
	}
	if len(tail) > 10240 || len(bytes.Trim(tail, "\x00")) != 0 {
		return m, errors.New("unexpected tar trailing data")
	}
	if limited.N == 0 {
		return m, errors.New("archive decompression limit exceeded")
	}
	if _, err = br.Peek(1); err != io.EOF {
		if err != nil {
			return m, err
		}
		return m, errors.New("unexpected gzip trailing data")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return m, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err = dec.Decode(&m); err != nil {
		return m, err
	}
	if dec.Decode(new(any)) != io.EOF {
		return m, errors.New("unexpected manifest trailing data")
	}
	if m.FormatVersion != 1 || m.AppVersion == "" || m.Schema < 1 || m.CreatedAt.IsZero() || len(m.Files) != 2 {
		return m, errors.New("unsupported or incomplete backup manifest")
	}
	for _, name := range []string{"app.sqlite", "notification.key"} {
		entry, ok := m.Files[name]
		if !ok {
			return m, errors.New("missing file digest")
		}
		actual, err := fileDigest(ctx, filepath.Join(dir, name))
		if err != nil {
			return m, err
		}
		if actual != entry {
			return m, fmt.Errorf("backup checksum mismatch: %s", name)
		}
	}
	key, err := readKey(dir)
	if err != nil {
		return m, err
	}
	if m.InstanceID != instanceID(key) {
		return m, errors.New("backup instance identifier mismatch")
	}
	schema, counts, err := inspectSnapshot(ctx, dir, key)
	if err != nil {
		return m, err
	}
	if schema != m.Schema || !reflect.DeepEqual(counts, m.Counts) {
		return m, errors.New("backup schema or asset counts mismatch")
	}
	return m, nil
}
func readOnlySnapshot(path string) (*sql.DB, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: absolute}
	q := url.Values{"mode": {"ro"}, "immutable": {"1"}}
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}
func inspectSnapshot(ctx context.Context, dir string, key []byte) (int64, map[string]int64, error) {
	db, err := readOnlySnapshot(filepath.Join(dir, "app.sqlite"))
	if err != nil {
		return 0, nil, err
	}
	defer db.Close()
	digests, latest, err := migrationDigests(migrations.Files)
	if err != nil {
		return 0, nil, err
	}
	schema, err := inspectHistory(ctx, db, digests, latest)
	if err != nil {
		return 0, nil, err
	}
	if schema < 1 {
		return 0, nil, errors.New("database is not initialized")
	}
	if err = integrity(ctx, db); err != nil {
		return 0, nil, err
	}
	counts := map[string]int64{}
	tables := append([]string{}, countTables...)
	if schema >= 3 {
		tables = append(tables, "domain_renewals")
	}
	if schema >= 4 {
		tables = append(tables, "renewal_requests")
	}
	for _, table := range tables {
		var n int64
		if err = db.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil {
			return 0, nil, err
		}
		counts[table] = n
	}
	if counts["operator"] != 1 {
		return 0, nil, errors.New("backup requires an initialized operator")
	}
	if schema >= 2 {
		var encrypted string
		if err = db.QueryRowContext(ctx, "SELECT encrypted_key FROM notification_config WHERE id=1").Scan(&encrypted); err != nil {
			return 0, nil, err
		}
		if err = validateNotificationCipher(key, encrypted); err != nil {
			return 0, nil, err
		}
	}
	return schema, counts, nil
}

// The versioned format is shared with automation's AES-GCM device-key storage.
// A real automation round-trip test guards against format changes drifting.
func validateNotificationCipher(key []byte, encrypted string) error {
	if encrypted == "" {
		return nil
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	raw, err := base64.StdEncoding.DecodeString(encrypted)
	if err != nil || len(raw) < aead.NonceSize()+aead.Overhead() {
		return errors.New("invalid encrypted notification key")
	}
	if _, err = aead.Open(nil, raw[:aead.NonceSize()], raw[aead.NonceSize():], []byte("bark-device-key:v1")); err != nil {
		return errors.New("notification.key does not match the database")
	}
	return nil
}
