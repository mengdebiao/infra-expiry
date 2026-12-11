package platform

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/database"
)

// digestStore writes each digest through Goose's transaction, so migration SQL,
// Goose version and our immutable-file evidence commit or roll back together.
type digestStore struct {
	database.Store
	digests map[int64]string
}

func (s *digestStore) CreateVersionTable(ctx context.Context, db database.DBTxConn) error {
	if e := s.Store.CreateVersionTable(ctx, db); e != nil {
		return e
	}
	_, e := db.ExecContext(ctx, `CREATE TABLE migration_digests(version INTEGER PRIMARY KEY,sha256 TEXT NOT NULL CHECK(length(sha256)=64))`)
	return e
}
func (s *digestStore) Insert(ctx context.Context, db database.DBTxConn, r database.InsertRequest) error {
	if e := s.Store.Insert(ctx, db, r); e != nil {
		return e
	}
	if r.Version == 0 {
		return nil
	}
	digest, ok := s.digests[r.Version]
	if !ok {
		return fmt.Errorf("migration %d has no digest", r.Version)
	}
	_, e := db.ExecContext(ctx, `INSERT INTO migration_digests(version,sha256) VALUES(?,?)`, r.Version, digest)
	return e
}
func migrationDigests(files fs.FS) (map[int64]string, int64, error) {
	entries, e := fs.ReadDir(files, ".")
	if e != nil {
		return nil, 0, e
	}
	digests := map[int64]string{}
	var latest int64
	pattern := regexp.MustCompile(`^([0-9]+)_.+\.sql$`)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		m := pattern.FindStringSubmatch(entry.Name())
		if m == nil {
			continue
		}
		v, e := strconv.ParseInt(m[1], 10, 64)
		if e != nil || v < 1 {
			return nil, 0, fmt.Errorf("invalid migration version: %s", entry.Name())
		}
		if _, ok := digests[v]; ok {
			return nil, 0, fmt.Errorf("duplicate migration version %d", v)
		}
		data, e := fs.ReadFile(files, entry.Name())
		if e != nil {
			return nil, 0, e
		}
		if disablesTransactions(data) {
			return nil, 0, fmt.Errorf("migration %d must execute in a transaction", v)
		}
		sum := sha256.Sum256(data)
		digests[v] = hex.EncodeToString(sum[:])
		if v > latest {
			latest = v
		}
	}
	if latest == 0 {
		return nil, 0, errors.New("no embedded SQL migrations")
	}
	return digests, latest, nil
}

// Goose recognizes annotations on comment lines, removes comment markers and
// the first +goose token, then trims command whitespace and folds its case.
// Match that extraction rather than a literal substring so spaces/tabs cannot
// silently opt a migration out of its SQL/version/digest transaction.
func disablesTransactions(data []byte) bool {
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "--") || !strings.Contains(line, "+goose") {
			continue
		}
		command := strings.ReplaceAll(line, "--", "")
		command = strings.TrimSpace(strings.Replace(command, "+goose", "", 1))
		if strings.EqualFold(command, "NO TRANSACTION") {
			return true
		}
	}
	return false
}

func inspectHistory(ctx context.Context, db *sql.DB, digests map[int64]string, latest int64) (int64, error) {
	var exists int
	if e := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name='goose_db_version'`).Scan(&exists); e != nil {
		return 0, e
	}
	if exists == 0 {
		return 0, nil
	}
	rows, e := db.QueryContext(ctx, `SELECT version_id FROM goose_db_version WHERE is_applied=1 AND version_id>0 ORDER BY version_id`)
	if e != nil {
		return 0, e
	}
	var versions []int64
	for rows.Next() {
		var v int64
		if e = rows.Scan(&v); e != nil {
			rows.Close()
			return 0, e
		}
		versions = append(versions, v)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return 0, e
	}
	var current int64
	applied := map[int64]bool{}
	for _, v := range versions {
		if applied[v] {
			return 0, fmt.Errorf("migration %d is recorded more than once", v)
		}
		applied[v] = true
		if v > latest {
			return 0, fmt.Errorf("database schema %d is newer than binary schema %d", v, latest)
		}
		expected, ok := digests[v]
		if !ok {
			return 0, fmt.Errorf("applied migration %d is absent from binary", v)
		}
		var recorded string
		if e = db.QueryRowContext(ctx, `SELECT sha256 FROM migration_digests WHERE version=?`, v).Scan(&recorded); e != nil {
			return 0, fmt.Errorf("migration %d lacks recorded digest: %w", v, e)
		}
		if recorded != expected {
			return 0, fmt.Errorf("historical migration %d digest mismatch", v)
		}
		if v > current {
			current = v
		}
	}
	for version := range digests {
		if version <= current && !applied[version] {
			return 0, fmt.Errorf("migration history is missing version %d", version)
		}
	}
	// A formerly applied version must never be silently removed from the ledger.
	var count int
	if e = db.QueryRowContext(ctx, `SELECT count(*) FROM migration_digests`).Scan(&count); e != nil {
		return 0, e
	}
	if count != len(versions) {
		return 0, errors.New("migration version and digest ledgers disagree")
	}
	return current, nil
}
func integrity(ctx context.Context, db *sql.DB) error {
	rows, e := db.QueryContext(ctx, "PRAGMA integrity_check")
	if e != nil {
		return e
	}
	for rows.Next() {
		var result string
		if e = rows.Scan(&result); e != nil {
			rows.Close()
			return e
		}
		if result != "ok" {
			rows.Close()
			return errors.New("database integrity check failed")
		}
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	rows, e = db.QueryContext(ctx, "PRAGMA foreign_key_check")
	if e != nil {
		return e
	}
	defer rows.Close()
	if rows.Next() {
		return errors.New("database foreign key check failed")
	}
	return rows.Err()
}
func migrate(ctx context.Context, db *sql.DB, cfg Config, files fs.FS) error {
	started := time.Now()
	digests, latest, e := migrationDigests(files)
	if e != nil {
		return startupFailure("database_history", e)
	}
	current, e := inspectHistory(ctx, db, digests, latest)
	if e != nil {
		return startupFailure("database_history", e)
	}
	LogStartup(ctx, "数据库历史检查通过", "current_schema", current, "target_schema", latest)
	if e = integrity(ctx, db); e != nil {
		return startupFailure("database_integrity", e)
	}
	LogStartup(ctx, "数据库完整性检查通过")
	pending := 0
	for version := range digests {
		if version > current {
			pending++
		}
	}
	if current == 0 {
		LogStartup(ctx, "首次初始化数据库", "current_schema", current, "target_schema", latest, "pending_migrations", pending)
	} else if pending > 0 {
		LogStartup(ctx, "数据库需要升级", "from_schema", current, "to_schema", latest, "pending_migrations", pending)
	}
	if current > 0 && current < latest {
		backupStarted := time.Now()
		LogStartup(ctx, "开始生成升级前数据库快照")
		backup, err := createBackup(ctx, db, cfg.DataDir, current, latest)
		if err != nil {
			return startupFailure("database_backup", fmt.Errorf("upgrade backup failed: %w", err))
		}
		LogStartup(ctx, "升级前数据库快照生成成功", "file", filepath.Base(backup), "duration_ms", time.Since(backupStarted).Milliseconds())
	}
	base, e := database.NewStore(database.DialectSQLite3, "goose_db_version")
	if e != nil {
		return startupFailure("database_migration", e)
	}
	options := []goose.ProviderOption{goose.WithStore(&digestStore{Store: base, digests: digests}), goose.WithDisableGlobalRegistry(true)}
	options = append(options, migrationLogOptions(ctx)...)
	provider, e := goose.NewProvider("", db, files, options...)
	if e != nil {
		return startupFailure("database_migration", e)
	}
	// Startup is exclusive. A single physical connection keeps the temporary
	// migration context instance-local, without process-wide timezone state.
	loc, e := cfg.BusinessLocation()
	if e != nil {
		return startupFailure("database_migration", e)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	defer func() {
		db.ExecContext(context.Background(), "DROP TABLE IF EXISTS temp.infra_expiry_migration_context")
		db.SetMaxOpenConns(4)
		db.SetMaxIdleConns(4)
	}()
	if _, e = db.ExecContext(ctx, "CREATE TEMP TABLE infra_expiry_migration_context(timezone TEXT NOT NULL)"); e != nil {
		return startupFailure("database_migration", e)
	}
	if _, e = db.ExecContext(ctx, "INSERT INTO temp.infra_expiry_migration_context VALUES(?)", loc.String()); e != nil {
		return startupFailure("database_migration", e)
	}
	if _, e = provider.Up(ctx); e != nil {
		return startupFailure("database_migration", fmt.Errorf("migration failed: %w", e))
	}
	if e = integrity(ctx, db); e != nil {
		return startupFailure("database_integrity", e)
	}
	_, e = inspectHistory(ctx, db, digests, latest)
	if e != nil {
		return startupFailure("database_history", e)
	}
	if current == 0 {
		LogStartup(ctx, "数据库初始化完成并通过校验", "schema", latest, "duration_ms", time.Since(started).Milliseconds())
	} else if pending > 0 {
		LogStartup(ctx, "数据库升级完成并通过校验", "from_schema", current, "to_schema", latest, "duration_ms", time.Since(started).Milliseconds())
	} else {
		LogStartup(ctx, "数据库已是最新版本，无需迁移", "schema", latest)
	}
	return nil
}
func createBackup(ctx context.Context, db *sql.DB, dir string, current, latest int64) (string, error) {
	folder := filepath.Join(dir, "backups")
	if e := os.MkdirAll(folder, 0700); e != nil {
		return "", e
	}
	path := filepath.Join(folder, fmt.Sprintf("schema-%06d-to-%06d-%s.sqlite", current, latest, time.Now().UTC().Format("20060102T150405.000000000Z")))
	if err := snapshotDatabase(ctx, db, path); err != nil {
		return "", err
	}
	return path, nil
}

func snapshotDatabase(ctx context.Context, db *sql.DB, path string) (err error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	if err = file.Close(); err != nil {
		os.Remove(path)
		return err
	}
	defer func() {
		if err != nil {
			os.Remove(path)
		}
	}()
	// VACUUM INTO reads a single SQLite snapshot including WAL pages.
	if _, err = db.ExecContext(ctx, "VACUUM INTO ?", path); err != nil {
		return err
	}
	backup, err := readOnlySnapshot(path)
	if err != nil {
		return err
	}
	err = errors.Join(integrity(ctx, backup), backup.Close())
	if err != nil {
		return err
	}
	file, err = os.OpenFile(path, os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	return errors.Join(file.Sync(), file.Close())
}
