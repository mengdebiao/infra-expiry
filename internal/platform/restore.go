package platform

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// Restore never overwrites data. Both files are verified before publication,
// and the application directory lock stays held through completion.
func Restore(ctx context.Context, cfg Config, archive string) (m BackupManifest, err error) {
	dir, err := canonicalPath(cfg.DataDir)
	if err != nil {
		return m, err
	}
	if err = privateDirectory(dir); err != nil {
		return m, err
	}
	if err = emptyRestoreDirectory(dir); err != nil {
		return m, err
	}
	release, err := directoryLock(dir, ".upgrade.lock")
	if err != nil {
		return m, err
	}
	defer release()
	if err = emptyRestoreDirectory(dir); err != nil {
		return m, err
	}
	work, err := os.MkdirTemp(dir, ".restore-")
	if err != nil {
		return m, err
	}
	defer os.RemoveAll(work)
	m, err = unpackAndVerify(ctx, archive, work)
	if err != nil {
		return m, err
	}
	if err = ctx.Err(); err != nil {
		return m, err
	}
	var published []string
	success := false
	marker := filepath.Join(dir, ".restore-in-progress")
	if err = writeSynced(marker, []byte("Restore publication incomplete. Restore the archive into a new empty directory.\n")); err != nil {
		return m, err
	}
	if err = syncDirectory(dir); err != nil {
		os.Remove(marker)
		return m, err
	}
	defer func() {
		if !success {
			err = errors.Join(err, rollbackRestore(dir, marker, published))
		}
	}()
	for _, name := range []string{"app.sqlite", "notification.key"} {
		target := filepath.Join(dir, name)
		if err = os.Link(filepath.Join(work, name), target); err != nil {
			return m, err
		}
		published = append(published, target)
	}
	if err = syncDirectory(dir); err != nil {
		return m, err
	}
	// Both data files are now durable. Finalization failures preserve the pair
	// and, if removal failed, the marker; never roll back a completed publication.
	success = true
	if err = os.Remove(marker); err != nil {
		return m, err
	}
	if err = syncDirectory(dir); err != nil {
		return m, err
	}
	return m, nil
}
func emptyRestoreDirectory(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() != ".upgrade.lock" {
			return errors.New("restore requires an empty data directory")
		}
		if _, err = privateFile(filepath.Join(dir, entry.Name()), 4096); err != nil {
			return err
		}
	}
	return nil
}
func directoryLock(dir, name string) (func() error, error) {
	path := filepath.Join(dir, name)
	if _, err := os.Lstat(path); err == nil {
		if _, err = privateFile(path, 4096); err != nil {
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, errors.New("data or backup directory is already locked by an application or maintenance operation")
	}
	return func() error { return errors.Join(syscall.Flock(int(f.Fd()), syscall.LOCK_UN), f.Close()) }, nil
}

func checkRestoreMarker(dir string) error {
	_, err := os.Lstat(filepath.Join(dir, ".restore-in-progress"))
	if err == nil {
		return errors.New("interrupted restore detected; restore the archive into a new empty data directory")
	}
	if !os.IsNotExist(err) {
		return err
	}
	return nil
}

func rollbackRestore(dir, marker string, published []string) error {
	var cleanupErr error
	for _, path := range published {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			cleanupErr = errors.Join(cleanupErr, err)
		}
	}
	if cleanupErr != nil {
		return cleanupErr
	}
	if err := syncDirectory(dir); err != nil {
		return err
	}
	if err := os.Remove(marker); err != nil && !os.IsNotExist(err) {
		return err
	}
	return syncDirectory(dir)
}
