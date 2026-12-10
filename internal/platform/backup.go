package platform

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

type BackupFile struct {
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}
type BackupManifest struct {
	FormatVersion int                   `json:"format_version"`
	AppVersion    string                `json:"app_version"`
	Schema        int64                 `json:"schema"`
	CreatedAt     time.Time             `json:"created_at"`
	InstanceID    string                `json:"instance_id"`
	Files         map[string]BackupFile `json:"files"`
	Counts        map[string]int64      `json:"counts"`
}
type BackupReport struct {
	Archive  string         `json:"archive"`
	Manifest BackupManifest `json:"manifest"`
	Removed  []string       `json:"removed,omitempty"`
	Warnings []string       `json:"warnings,omitempty"`
}

var backupName = regexp.MustCompile(`^backup-([a-f0-9]{16})-([0-9]{8}T[0-9]{6}\.[0-9]{9}Z)\.tar\.gz$`)

// Backup requires an initialized, stopped instance. Upgrade snapshots remain
// separate; this portable archive also preserves the notification encryption key.
func Backup(ctx context.Context, cfg Config, outputDir string, keep int) (BackupReport, error) {
	var r BackupReport
	if outputDir == "" || keep < 0 {
		return r, errors.New("backup requires an output directory and nonnegative keep count")
	}
	source, err := canonicalPath(cfg.DataDir)
	if err != nil {
		return r, err
	}
	output, err := canonicalPath(outputDir)
	if err != nil {
		return r, err
	}
	unsafe, err := directoriesOverlap(source, output)
	if err != nil {
		return r, err
	}
	if unsafe {
		return r, errors.New("backup output must be separate from the data directory")
	}
	if _, err = privateFile(filepath.Join(source, "app.sqlite"), maxDatabaseSize); err != nil {
		return r, fmt.Errorf("initialized database required: %w", err)
	}
	if err = privateDirectory(output); err != nil {
		return r, err
	}
	release, err := directoryLock(output, ".backup.lock")
	if err != nil {
		return r, err
	}
	defer release()
	cfg.DataDir = source
	db, closeDB, err := openLocked(ctx, cfg)
	if err != nil {
		return r, err
	}
	defer closeDB()
	key, err := readKey(source)
	if err != nil {
		return r, err
	}
	if err = ctx.Err(); err != nil {
		return r, err
	}
	info, err := os.Stat(filepath.Join(source, "app.sqlite"))
	if err != nil {
		return r, err
	}
	// Snapshot, compressed archive and a small verification reserve coexist.
	if err = requireSpace(output, uint64(info.Size())*3+(16<<20)); err != nil {
		return r, err
	}
	work, err := os.MkdirTemp(output, ".backup-")
	if err != nil {
		return r, err
	}
	defer os.RemoveAll(work)
	if err = snapshotDatabase(ctx, db, filepath.Join(work, "app.sqlite")); err != nil {
		return r, err
	}
	if err = writeSynced(filepath.Join(work, "notification.key"), key); err != nil {
		return r, err
	}
	schema, counts, err := inspectSnapshot(ctx, work, key)
	if err != nil {
		return r, err
	}
	r.Manifest = BackupManifest{FormatVersion: 1, AppVersion: cfg.Version, Schema: schema, CreatedAt: time.Now().UTC(), InstanceID: instanceID(key), Files: map[string]BackupFile{}, Counts: counts}
	if r.Manifest.AppVersion == "" {
		r.Manifest.AppVersion = "dev"
	}
	for _, name := range []string{"app.sqlite", "notification.key"} {
		entry, err := fileDigest(ctx, filepath.Join(work, name))
		if err != nil {
			return r, err
		}
		r.Manifest.Files[name] = entry
	}
	raw, err := json.MarshalIndent(r.Manifest, "", "  ")
	if err != nil {
		return r, err
	}
	if err = writeSynced(filepath.Join(work, "manifest.json"), raw); err != nil {
		return r, err
	}
	temp := filepath.Join(work, "archive.tar.gz")
	if err = packArchive(ctx, work, temp); err != nil {
		return r, err
	}
	name := fmt.Sprintf("backup-%s-%s.tar.gz", r.Manifest.InstanceID, r.Manifest.CreatedAt.Format("20060102T150405.000000000Z"))
	check, err := os.MkdirTemp(work, "verify-")
	if err != nil {
		return r, err
	}
	if _, err = unpackAndVerify(ctx, temp, check); err != nil {
		return r, err
	}
	if err = os.RemoveAll(check); err != nil {
		return r, err
	}
	r.Archive = filepath.Join(output, name)
	if err = ctx.Err(); err != nil {
		return r, err
	}
	// Hard-link publication is atomic and refuses to overwrite an existing file.
	if err = os.Link(temp, r.Archive); err != nil {
		return r, err
	}
	if err = syncDirectory(output); err != nil {
		os.Remove(r.Archive)
		return r, err
	}
	if keep > 0 {
		r.Removed, r.Warnings = retainBackups(ctx, output, r.Manifest.InstanceID, keep, r.Archive)
	}
	return r, nil
}
func instanceID(key []byte) string { sum := sha256.Sum256(key); return hex.EncodeToString(sum[:8]) }
func retainBackups(ctx context.Context, dir, id string, keep int, published string) ([]string, []string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, []string{err.Error()}
	}
	type candidate struct {
		path    string
		created time.Time
	}
	var valid []candidate
	var warnings []string
	for _, entry := range entries {
		match := backupName.FindStringSubmatch(entry.Name())
		if match == nil || match[1] != id || !entry.Type().IsRegular() {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		// A clock rollback must never prune the archive this call just published.
		if path == published {
			continue
		}
		m, err := VerifyBackup(ctx, path)
		if err != nil {
			warnings = append(warnings, "kept unverified backup: "+entry.Name())
			continue
		}
		if m.InstanceID != id || m.CreatedAt.Format("20060102T150405.000000000Z") != match[2] {
			warnings = append(warnings, "kept mismatched backup: "+entry.Name())
			continue
		}
		valid = append(valid, candidate{path, m.CreatedAt})
	}
	sort.Slice(valid, func(i, j int) bool { return valid[i].created.After(valid[j].created) })
	var removed []string
	for i := keep - 1; i < len(valid); i++ {
		if ctx.Err() != nil {
			warnings = append(warnings, "retention interrupted")
			break
		}
		if err = os.Remove(valid[i].path); err != nil {
			warnings = append(warnings, "could not remove backup: "+filepath.Base(valid[i].path))
		} else {
			removed = append(removed, valid[i].path)
		}
	}
	if len(removed) > 0 {
		if err = syncDirectory(dir); err != nil {
			warnings = append(warnings, "backup directory sync failed")
		}
	}
	return removed, warnings
}
func canonicalPath(path string) (string, error) {
	if path == "" {
		return "", errors.New("directory is required")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	p := abs
	var suffix []string
	for {
		resolved, err := filepath.EvalSymlinks(p)
		if err == nil {
			for i := len(suffix) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, suffix[i])
			}
			return resolved, nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(p)
		if parent == p {
			return "", err
		}
		suffix = append(suffix, filepath.Base(p))
		p = parent
	}
}
func containsPath(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && (rel == "." || rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)))
}
func privateDirectory(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return errors.New("directory must be private (0700)")
	}
	return nil
}
func privateFile(path string, max int64) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > max {
		return nil, errors.New("expected private regular file within size limit")
	}
	return info, nil
}
func readKey(dir string) ([]byte, error) {
	p := filepath.Join(dir, "notification.key")
	info, err := privateFile(p, 32)
	if err != nil || info.Size() != 32 {
		return nil, errors.New("notification.key must be a private regular 32-byte file")
	}
	return os.ReadFile(p)
}
func writeSynced(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, we := f.Write(data)
	return errors.Join(we, f.Sync(), f.Close())
}
func syncDirectory(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

// Filesystem identity detects case-insensitive and same-directory mount aliases.
func directoriesOverlap(a, b string) (bool, error) {
	if containsPath(a, b) || containsPath(b, a) {
		return true, nil
	}
	for _, pair := range [][2]string{{a, b}, {b, a}} {
		root, err := os.Stat(pair[0])
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return false, err
		}
		for path := pair[1]; ; path = filepath.Dir(path) {
			current, err := os.Stat(path)
			if err == nil && os.SameFile(root, current) {
				return true, nil
			}
			if err != nil && !os.IsNotExist(err) {
				return false, err
			}
			if parent := filepath.Dir(path); parent == path {
				break
			}
		}
	}
	return false, nil
}
