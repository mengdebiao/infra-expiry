package platform

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRestoreRollbackKeepsMarkerWhenFileCleanupFails(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, ".restore-in-progress")
	if err := os.WriteFile(marker, []byte("incomplete"), 0600); err != nil {
		t.Fatal(err)
	}
	blocked := filepath.Join(dir, "app.sqlite")
	if err := os.Mkdir(blocked, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(blocked, "cannot-remove-directory"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := rollbackRestore(dir, marker, []string{blocked}); err == nil {
		t.Fatal("ignored cleanup failure")
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("removed interruption marker despite failed rollback")
	}
	if err := checkRestoreMarker(dir); err == nil {
		t.Fatal("application could start after failed rollback")
	}
}
func TestRestoreRollbackRemovesMarkerAfterCompleteCleanup(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, ".restore-in-progress")
	path := filepath.Join(dir, "app.sqlite")
	for _, p := range []string{marker, path} {
		if err := os.WriteFile(p, []byte("remove"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := rollbackRestore(dir, marker, []string{path}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{marker, path} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatal("rollback left files")
		}
	}
}
