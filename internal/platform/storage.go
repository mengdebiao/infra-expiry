package platform

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

type StorageInfo struct {
	Path           string `json:"path"`
	TotalBytes     uint64 `json:"total_bytes"`
	AvailableBytes uint64 `json:"available_bytes"`
}

// Storage works without opening SQLite or creating the requested directory.
func Storage(path string) (StorageInfo, error) {
	p, err := filepath.Abs(path)
	if err != nil {
		return StorageInfo{}, err
	}
	for {
		_, err = os.Stat(p)
		if err == nil {
			break
		}
		if !os.IsNotExist(err) {
			return StorageInfo{}, err
		}
		parent := filepath.Dir(p)
		if parent == p {
			return StorageInfo{}, err
		}
		p = parent
	}
	var s syscall.Statfs_t
	if err = syscall.Statfs(p, &s); err != nil {
		return StorageInfo{}, err
	}
	return StorageInfo{Path: p, TotalBytes: uint64(s.Blocks) * uint64(s.Bsize), AvailableBytes: uint64(s.Bavail) * uint64(s.Bsize)}, nil
}
func requireSpace(path string, bytes uint64) error {
	s, err := Storage(path)
	if err != nil {
		return err
	}
	if s.AvailableBytes < bytes {
		return fmt.Errorf("insufficient disk space: need at least %d bytes, available %d; run storage", bytes, s.AvailableBytes)
	}
	return nil
}
