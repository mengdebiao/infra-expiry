package platform

import (
	"context"
	"errors"
	"io/fs"

	"github.com/mengdebiao/infra-expiry/migrations"
)

type MaintenanceResult struct {
	Current int64 `json:"current"`
	Latest  int64 `json:"latest"`
	Pending int64 `json:"pending"`
}

// Maintenance takes the same exclusive application lock. Unlike Open it never
// migrates; status therefore inspects the actual installed schema.
func Maintenance(ctx context.Context, cfg Config, command string) (MaintenanceResult, error) {
	return maintenanceWithMigrations(ctx, cfg, command, migrations.Files)
}
func maintenanceWithMigrations(ctx context.Context, cfg Config, command string, files fs.FS) (MaintenanceResult, error) {
	result := MaintenanceResult{}
	if command != "status" {
		return result, errors.New("maintenance command must be status")
	}
	db, closeDB, e := openLocked(ctx, cfg)
	if e != nil {
		return result, e
	}
	defer closeDB()
	digests, latest, e := migrationDigests(files)
	if e != nil {
		return result, e
	}
	current, e := inspectHistory(ctx, db, digests, latest)
	if e != nil {
		return result, e
	}
	if e = integrity(ctx, db); e != nil {
		return result, e
	}
	result.Current = current
	result.Latest = latest
	for version := range digests {
		if version > current {
			result.Pending++
		}
	}
	return result, e
}
