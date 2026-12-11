package platform_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mengdebiao/infra-expiry/internal/automation"
	"github.com/mengdebiao/infra-expiry/internal/identity"
	"github.com/mengdebiao/infra-expiry/internal/platform"
)

func backupFixture(t *testing.T) platform.Config {
	t.Helper()
	c := platform.Config{DataDir: privateTempDir(t), Version: "backup-test", OperatorUsername: "owner", OperatorPassword: "fixture-password-123"}
	db, closeDB, err := platform.Open(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	defer closeDB()
	if _, err = identity.New(db, c); err != nil {
		t.Fatal(err)
	}
	s, err := automation.New(db, c)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err = s.ConfigureNotifications(context.Background(), map[string]any{"bark_device_key": "fixture-device-key", "enabled": false}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"INSERT INTO groups(id,name,created_at,updated_at) VALUES(1,'fixture','x','x')",
		"INSERT INTO domains(name,group_id,auto_check,expires_on,created_at,updated_at) VALUES('example.com',1,0,'2026-12-19T15:59:59.000000000Z','x','x')",
		"INSERT INTO servers(id,name,group_id,renewal_price,currency,expires_on,created_at,updated_at) VALUES(1,'fixture-server',1,'39.90','USD','2027-12-20T15:59:59.000000000Z','x','x')",
		"INSERT INTO server_renewals(server_id,price,currency,expires_on,created_at,updated_at) VALUES(1,'39.90','USD','2027-12-20T15:59:59.000000000Z','x','x')",
		"INSERT INTO domain_renewals(domain_id,expires_on,renewed_on,price,currency,notes,created_at,updated_at) VALUES(1,'2026-12-19T15:59:59.000000000Z','2026-01-01',NULL,'CNY','known history','x','x')",
		"INSERT INTO ssl_monitors(host,group_id,auto_check,created_at,updated_at) VALUES('example.com',1,0,'x','x')",
	} {
		if _, err = db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return c
}
func readMembers(t *testing.T, path string) map[string][]byte {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	result := map[string][]byte{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		result[h.Name] = b
	}
	return result
}
func writeMembers(t *testing.T, members map[string][]byte, extra *tar.Header) string {
	t.Helper()
	path := filepath.Join(privateTempDir(t), "modified.tar.gz")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tr := tar.NewWriter(gz)
	for _, name := range []string{"manifest.json", "app.sqlite", "notification.key"} {
		b := members[name]
		if err = tr.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: int64(len(b)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err = tr.Write(b); err != nil {
			t.Fatal(err)
		}
	}
	if extra != nil {
		if err = tr.WriteHeader(extra); err != nil {
			t.Fatal(err)
		}
	}
	if err = tr.Close(); err != nil {
		t.Fatal(err)
	}
	if err = gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}
func TestCompleteBackupPreservesSnapshotAndKey(t *testing.T) {
	ctx := context.Background()
	c := backupFixture(t)
	out := privateTempDir(t)
	r, err := platform.Backup(ctx, c, out, 14)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(r.Archive)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("permissions: %v %v", info, err)
	}
	m, err := platform.VerifyBackup(ctx, r.Archive)
	if err != nil {
		t.Fatal(err)
	}
	if m.Schema != 8 || m.AppVersion != "backup-test" || m.Counts["domains"] != 1 || m.Counts["server_renewals"] != 1 || m.Counts["domain_renewals"] != 1 {
		t.Fatalf("manifest: %+v", m)
	}
	members := readMembers(t, r.Archive)
	if len(members) != 3 {
		t.Fatal("unexpected archive content")
	}
	original, err := os.ReadFile(filepath.Join(c.DataDir, "notification.key"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(original, members["notification.key"]) {
		t.Fatal("notification key missing")
	}
	db, closeDB, err := platform.Open(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE domains SET name='changed.example'"); err != nil {
		t.Fatal(err)
	}
	closeDB()
	dest := platform.Config{DataDir: filepath.Join(privateTempDir(t), "restored")}
	if _, err = platform.Restore(ctx, dest, r.Archive); err != nil {
		t.Fatal(err)
	}
	db, closeDB, err = platform.Open(ctx, dest)
	if err != nil {
		t.Fatal(err)
	}
	defer closeDB()
	var domainHistory int
	if err = db.QueryRow("SELECT count(*) FROM domain_renewals WHERE price IS NULL AND renewed_on='2026-01-01' AND notes='known history'").Scan(&domainHistory); err != nil || domainHistory != 1 {
		t.Fatal(domainHistory, err)
	}
	var name, price, username, encrypted string
	for _, q := range []struct {
		sql   string
		value *string
	}{
		{"SELECT name FROM domains", &name}, {"SELECT price FROM server_renewals", &price}, {"SELECT username FROM operator", &username}, {"SELECT encrypted_key FROM notification_config", &encrypted},
	} {
		if err = db.QueryRow(q.sql).Scan(q.value); err != nil {
			t.Fatal(err)
		}
	}
	if name != "example.com" || price != "39.90" || username != "owner" {
		t.Fatalf("restored values: %s %s %s", name, price, username)
	}
	key, err := os.ReadFile(filepath.Join(dest.DataDir, "notification.key"))
	if err != nil {
		t.Fatal(err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base64.StdEncoding.DecodeString(encrypted)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := aead.Open(nil, raw[:aead.NonceSize()], raw[aead.NonceSize():], []byte("bark-device-key:v1"))
	if err != nil || string(plain) != "fixture-device-key" {
		t.Fatal("restored notification cannot decrypt")
	}
}
func TestBackupRetentionOnlyRemovesValidSameInstance(t *testing.T) {
	ctx := context.Background()
	c := backupFixture(t)
	other := backupFixture(t)
	out := privateTempDir(t)
	foreign, err := platform.Backup(ctx, other, out, 0)
	if err != nil {
		t.Fatal(err)
	}
	unknown := filepath.Join(out, "leave-me.tar.gz")
	if err = os.WriteFile(unknown, []byte("unknown"), 0600); err != nil {
		t.Fatal(err)
	}
	first, err := platform.Backup(ctx, c, out, 0)
	if err != nil {
		t.Fatal(err)
	}
	corrupt := strings.TrimSuffix(first.Archive, ".tar.gz") + "-damaged.tar.gz"
	if err = os.WriteFile(corrupt, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	second, err := platform.Backup(ctx, c, out, 2)
	if err != nil {
		t.Fatal(err)
	}
	third, err := platform.Backup(ctx, c, out, 2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(first.Archive); !os.IsNotExist(err) {
		t.Fatal("old same-instance backup retained")
	}
	for _, p := range []string{foreign.Archive, unknown, corrupt, second.Archive, third.Archive} {
		if _, err = os.Stat(p); err != nil {
			t.Fatalf("unexpectedly removed %s", p)
		}
	}
}
func TestBackupRejectsUnsafeSourceAndDestination(t *testing.T) {
	ctx := context.Background()
	c := backupFixture(t)
	db, closeDB, err := platform.Open(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	_ = db
	if _, err = platform.Backup(ctx, c, privateTempDir(t), 14); err == nil {
		t.Fatal("accepted running application lock")
	}
	closeDB()
	for _, out := range []string{c.DataDir, filepath.Join(c.DataDir, "backups"), filepath.Dir(c.DataDir)} {
		if _, err = platform.Backup(ctx, c, out, 14); err == nil {
			t.Fatalf("unsafe output %s", out)
		}
	}
	alias := filepath.Join(privateTempDir(t), "alias")
	if err = os.Symlink(c.DataDir, alias); err != nil {
		t.Fatal(err)
	}
	if _, err = platform.Backup(ctx, c, filepath.Join(alias, "backups"), 14); err == nil {
		t.Fatal("accepted aliased output")
	}
	keyPath := filepath.Join(c.DataDir, "notification.key")
	key, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]byte{nil, []byte("short"), bytes.Repeat([]byte{1}, 32)} {
		if err = os.WriteFile(keyPath, bad, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err = platform.Backup(ctx, c, privateTempDir(t), 14); err == nil {
			t.Fatal("accepted invalid key")
		}
	}
	os.WriteFile(keyPath, key, 0600)
	if _, err = platform.Backup(ctx, c, privateTempDir(t), -1); err == nil {
		t.Fatal("accepted negative retention")
	}
	empty := platform.Config{DataDir: privateTempDir(t)}
	if _, err = platform.Backup(ctx, empty, privateTempDir(t), 14); err == nil {
		t.Fatal("backed up uninitialized database")
	}
	if _, err = os.Stat(filepath.Join(empty.DataDir, "app.sqlite")); !os.IsNotExist(err) {
		t.Fatal("backup created a new database")
	}
}
func TestRestoreRejectsBadArchivesWithoutPublishingFiles(t *testing.T) {
	ctx := context.Background()
	c := backupFixture(t)
	r, err := platform.Backup(ctx, c, privateTempDir(t), 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []*tar.Header{
		{Name: "../escape", Typeflag: tar.TypeReg},
		{Name: "unknown", Typeflag: tar.TypeReg},
		{Name: "app.sqlite", Typeflag: tar.TypeReg},
		{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "/tmp/escape"},
	} {
		t.Run(h.Name, func(t *testing.T) {
			path := writeMembers(t, readMembers(t, r.Archive), h)
			assertRejectedRestore(t, path)
		})
	}
	for _, kind := range []string{"digest", "schema", "counts", "format", "key", "gzip-tail", "truncated"} {
		t.Run(kind, func(t *testing.T) {
			members := readMembers(t, r.Archive)
			switch kind {
			case "digest":
				members["app.sqlite"][200] ^= 1
			case "key":
				members["notification.key"][0] ^= 1
			case "schema", "counts", "format":
				var m platform.BackupManifest
				if err = json.Unmarshal(members["manifest.json"], &m); err != nil {
					t.Fatal(err)
				}
				if kind == "schema" {
					m.Schema = 999
				}
				if kind == "counts" {
					m.Counts["domains"] = 500
				}
				if kind == "format" {
					m.FormatVersion = 999
				}
				members["manifest.json"], err = json.Marshal(m)
				if err != nil {
					t.Fatal(err)
				}
			}
			path := writeMembers(t, members, nil)
			if kind == "gzip-tail" {
				f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
				if err != nil {
					t.Fatal(err)
				}
				f.Write([]byte("tail"))
				f.Close()
			}
			if kind == "truncated" {
				info, err := os.Stat(path)
				if err != nil {
					t.Fatal(err)
				}
				os.Truncate(path, info.Size()-4)
			}
			assertRejectedRestore(t, path)
		})
	}
}
func assertRejectedRestore(t *testing.T, path string) {
	t.Helper()
	dest := platform.Config{DataDir: privateTempDir(t)}
	if _, err := platform.VerifyBackup(context.Background(), path); err == nil {
		t.Fatal("verified invalid archive")
	}
	if _, err := platform.Restore(context.Background(), dest, path); err == nil {
		t.Fatal("restored invalid archive")
	}
	for _, name := range []string{"app.sqlite", "notification.key"} {
		if _, err := os.Stat(filepath.Join(dest.DataDir, name)); !os.IsNotExist(err) {
			t.Fatalf("left %s after failure", name)
		}
	}
}
func TestRestorePreservesNonEmptyTargetAndLocks(t *testing.T) {
	c := backupFixture(t)
	r, err := platform.Backup(context.Background(), c, privateTempDir(t), 14)
	if err != nil {
		t.Fatal(err)
	}
	dest := platform.Config{DataDir: privateTempDir(t)}
	p := filepath.Join(dest.DataDir, "keep")
	os.WriteFile(p, []byte("keep exactly"), 0600)
	if _, err = platform.Restore(context.Background(), dest, r.Archive); err == nil {
		t.Fatal("overwrote nonempty target")
	}
	b, _ := os.ReadFile(p)
	if string(b) != "keep exactly" {
		t.Fatal("target changed")
	}
	db, closeDB, err := platform.Open(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	defer closeDB()
	_ = db
	if _, err = platform.Restore(context.Background(), c, r.Archive); err == nil {
		t.Fatal("restored to locked directory")
	}
}
func TestStorageDoesNotInitializeData(t *testing.T) {
	p := filepath.Join(privateTempDir(t), "not-created")
	info, err := platform.Storage(p)
	if err != nil || info.AvailableBytes == 0 || info.TotalBytes < info.AvailableBytes {
		t.Fatalf("storage: %+v %v", info, err)
	}
	if _, err = os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("storage created data directory")
	}
}

func privateTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestInterruptedRestorePreventsApplicationInitialization(t *testing.T) {
	dir := privateTempDir(t)
	if err := os.WriteFile(filepath.Join(dir, ".restore-in-progress"), []byte("incomplete"), 0600); err != nil {
		t.Fatal(err)
	}
	_, closeDB, err := platform.Open(context.Background(), platform.Config{DataDir: dir})
	if err == nil {
		closeDB()
		t.Fatal("application accepted an interrupted restore")
	}
	if _, err = os.Stat(filepath.Join(dir, "app.sqlite")); !os.IsNotExist(err) {
		t.Fatal("application initialized a database during interrupted restore")
	}
}

func TestBackupRejectsCaseAliasOfSource(t *testing.T) {
	c := backupFixture(t)
	source := filepath.Join(privateTempDir(t), "DataCase")
	if err := os.Rename(c.DataDir, source); err != nil {
		t.Fatal(err)
	}
	c.DataDir = source
	alias := filepath.Join(filepath.Dir(source), "datacase")
	a, err := os.Stat(source)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.Stat(alias)
	if os.IsNotExist(err) {
		t.Skip("case-sensitive filesystem")
	}
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(a, b) {
		t.Skip("distinct directories")
	}
	if _, err = platform.Backup(context.Background(), c, filepath.Join(alias, "backups"), 14); err == nil {
		t.Fatal("accepted same-inode case alias of data directory")
	}
}
func TestVerifyRejectsHiddenExtendedTarMetadata(t *testing.T) {
	c := backupFixture(t)
	r, err := platform.Backup(context.Background(), c, privateTempDir(t), 0)
	if err != nil {
		t.Fatal(err)
	}
	members := readMembers(t, r.Archive)
	path := filepath.Join(privateTempDir(t), "extended.tar.gz")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for _, name := range []string{"manifest.json", "app.sqlite", "notification.key"} {
		b := members[name]
		h := &tar.Header{Name: name, Typeflag: tar.TypeReg, Size: int64(len(b)), Mode: 0600, Format: tar.FormatPAX, PAXRecords: map[string]string{"comment": strings.Repeat("x", 65536)}}
		if err = tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err = tw.Write(b); err != nil {
			t.Fatal(err)
		}
	}
	if err = tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err = gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	assertRejectedRestore(t, path)
}

func TestBackupRetentionProtectsNewArchiveAfterClockRollback(t *testing.T) {
	c := backupFixture(t)
	out := privateTempDir(t)
	r, err := platform.Backup(context.Background(), c, out, 0)
	if err != nil {
		t.Fatal(err)
	}
	members := readMembers(t, r.Archive)
	m := r.Manifest
	m.CreatedAt = m.CreatedAt.Add(24 * time.Hour)
	members["manifest.json"], err = json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	path := writeMembers(t, members, nil)
	future := filepath.Join(out, "backup-"+m.InstanceID+"-"+m.CreatedAt.Format("20060102T150405.000000000Z")+".tar.gz")
	if err = os.Rename(path, future); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(r.Archive); err != nil {
		t.Fatal(err)
	}
	current, err := platform.Backup(context.Background(), c, out, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(current.Archive); err != nil {
		t.Fatal("newly published archive removed during clock rollback")
	}
	if _, err = platform.VerifyBackup(context.Background(), current.Archive); err != nil {
		t.Fatal(err)
	}
	for _, removed := range current.Removed {
		if removed == current.Archive {
			t.Fatal("reported current backup as removed")
		}
	}
}
func TestRealLegacySchemaTwoBackupRestoreUpgrade(t *testing.T) {
	archive := os.Getenv("INFRA_EXPIRY_SCHEMA_TWO_BACKUP")
	if archive == "" {
		t.Skip("set INFRA_EXPIRY_SCHEMA_TWO_BACKUP to a private schema2 archive for optional upgrade validation")
	}
	if _, e := os.Stat(archive); os.IsNotExist(e) {
		t.Skip("local preserved schema2 archive unavailable")
	}
	ctx := context.Background()
	before, e := os.ReadFile(archive)
	if e != nil {
		t.Fatal(e)
	}
	m, e := platform.VerifyBackup(ctx, archive)
	if e != nil || m.Schema != 2 {
		t.Fatalf("legacy verification schema=%d err=%v", m.Schema, e)
	}
	dest := platform.Config{DataDir: filepath.Join(privateTempDir(t), "restored")}
	if _, e = platform.Restore(ctx, dest, archive); e != nil {
		t.Fatal(e)
	}
	db, closeDB, e := platform.Open(ctx, dest)
	if e != nil {
		t.Fatal(e)
	}
	var n int64
	for _, table := range []string{"domains", "servers", "server_renewals"} {
		if e = db.QueryRow("SELECT count(*) FROM " + table).Scan(&n); e != nil || n != m.Counts[table] {
			t.Fatalf("%s count=%d err=%v", table, n, e)
		}
	}
	var schema int
	if e = db.QueryRow("SELECT max(version_id) FROM goose_db_version WHERE is_applied=1").Scan(&schema); e != nil || schema != 8 {
		t.Fatal(schema, e)
	}
	closeDB()
	after, e := os.ReadFile(archive)
	if e != nil || !bytes.Equal(before, after) {
		t.Fatal("legacy archive modified")
	}
}

// Catches portable backups omitting management metadata, persisted intent or independent request cache.
func TestLatestBackupRestoreManagement(t *testing.T) {
	c := backupFixture(t)
	ctx := context.Background()
	db, closeDB, e := platform.Open(ctx, c)
	if e != nil {
		t.Fatal(e)
	}
	for _, q := range []string{
		"UPDATE domains SET provider='custom domain provider',management_url='https://example.com/manage',management_status='retiring' WHERE id=1",
		"UPDATE servers SET management_url='https://example.com/server',management_status='archived' WHERE id=1",
		`INSERT INTO renewal_requests(request_key,domain_id,request_hash,response_json) VALUES('schema4-cache',1,'preserved','{"id":1}')`,
	} {
		if _, e = db.Exec(q); e != nil {
			t.Fatal(e)
		}
	}
	closeDB()
	report, e := platform.Backup(ctx, c, privateTempDir(t), 0)
	if e != nil {
		t.Fatal(e)
	}
	if report.Manifest.Schema != 8 || report.Manifest.Counts["renewal_requests"] != 1 {
		t.Fatal("latest schema missing from archive")
	}
	dest := platform.Config{DataDir: filepath.Join(privateTempDir(t), "restored")}
	if _, e = platform.Restore(ctx, dest, report.Archive); e != nil {
		t.Fatal(e)
	}
	db, closeDB, e = platform.Open(ctx, dest)
	if e != nil {
		t.Fatal(e)
	}
	defer closeDB()
	var n int
	for _, q := range []string{
		"SELECT count(*) FROM domains WHERE provider='custom domain provider' AND management_url='https://example.com/manage' AND management_status='retiring'",
		"SELECT count(*) FROM servers WHERE management_url='https://example.com/server' AND management_status='archived'",
		`SELECT count(*) FROM renewal_requests WHERE request_key='schema4-cache' AND request_hash='preserved' AND response_json='{"id":1}'`,
	} {
		if e = db.QueryRow(q).Scan(&n); e != nil || n != 1 {
			t.Fatal("restored fixture lost", n, e)
		}
	}
}
