package platform

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/mengdebiao/infra-expiry/migrations"
	_ "modernc.org/sqlite"
)

// Open holds an OS advisory lock until close; every database connection enables
// foreign keys, a bounded busy timeout, WAL and durable synchronization.
// Non-read-only BeginTx calls reserve the SQLite writer before any reads;
// explicit read-only transactions retain the driver's deferred WAL snapshots.
func Open(ctx context.Context, cfg Config) (*sql.DB, func() error, error) {
	return openWithMigrations(ctx, cfg, migrations.Files)
}
func openWithMigrations(ctx context.Context, cfg Config, files fs.FS) (*sql.DB, func() error, error) {
	started := time.Now()
	LogStartup(ctx, "开始准备数据库", "database", "app.sqlite")
	db, closeDB, err := openLocked(ctx, cfg)
	if err != nil {
		return nil, nil, startupFailure("database_open", err)
	}
	LogStartup(ctx, "数据库连接成功", "database", "app.sqlite", "duration_ms", time.Since(started).Milliseconds())
	if err = migrate(ctx, db, cfg, files); err != nil {
		closeDB()
		return nil, nil, err
	}
	return db, closeDB, nil
}

func openLocked(ctx context.Context, cfg Config) (*sql.DB, func() error, error) {
	if cfg.DataDir == "" {
		return nil, nil, errors.New("data directory is required")
	}
	if err := checkRestoreMarker(cfg.DataDir); err != nil {
		return nil, nil, err
	}
	if err := os.MkdirAll(cfg.DataDir, 0700); err != nil {
		return nil, nil, fmt.Errorf("create data directory: %w", err)
	}
	LogStartup(ctx, "数据目录准备完成")
	releaseLock, err := directoryLock(cfg.DataDir, ".upgrade.lock")
	if err != nil {
		return nil, nil, err
	}
	LogStartup(ctx, "实例数据目录锁已获取")
	if err = checkRestoreMarker(cfg.DataDir); err != nil {
		releaseLock()
		return nil, nil, err
	}
	var db *sql.DB
	var once sync.Once
	var closeErr error
	closeDB := func() error {
		once.Do(func() {
			if db != nil {
				closeErr = db.Close()
			}
			closeErr = errors.Join(closeErr, releaseLock())
		})
		return closeErr
	}
	path := filepath.Join(cfg.DataDir, "app.sqlite")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		closeDB()
		return nil, nil, err
	}
	file.Close()
	if err = os.Chmod(path, 0600); err != nil {
		closeDB()
		return nil, nil, err
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		closeDB()
		return nil, nil, err
	}
	u := url.URL{Scheme: "file", Path: absolute}
	q := url.Values{}
	// The pinned modernc driver applies this to every physical connection and
	// emits BEGIN IMMEDIATE for writable BeginTx, avoiding stale-snapshot upgrades.
	q.Set("_txlock", "immediate")
	for _, p := range []string{"foreign_keys(1)", "busy_timeout(5000)", "journal_mode(WAL)", "synchronous(FULL)"} {
		q.Add("_pragma", p)
	}
	u.RawQuery = q.Encode()
	db, err = sql.Open("sqlite", u.String())
	if err != nil {
		closeDB()
		return nil, nil, err
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(4)
	err = db.PingContext(ctx)
	if err != nil {
		closeDB()
		return nil, nil, err
	}
	return db, closeDB, nil
}
