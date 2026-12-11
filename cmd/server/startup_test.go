package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/mengdebiao/infra-expiry/internal/platform"
	"github.com/mengdebiao/infra-expiry/migrations"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/database"
)

func TestMainConfigurationFailureHelper(t *testing.T) {
	if os.Getenv("INFRA_EXPIRY_CONFIGURATION_TEST") != "1" {
		return
	}
	os.Args = []string{os.Args[0]}
	main()
}

func TestMainConfigurationFailuresHaveOneSafeTimestampedDiagnostic(t *testing.T) {
	for _, tc := range []struct{ variable, value string }{
		{"JOBS_WORKERS", "invalid"},
		{"ALLOW_PRIVATE_NETWORKS", "private-invalid-boolean"},
		{"BUSINESS_TIMEZONE", "private-invalid-timezone"},
		{"PUBLIC_ORIGIN", "private-invalid-origin"},
	} {
		t.Run(tc.variable, func(t *testing.T) {
			command := exec.Command(os.Args[0], "-test.run=^TestMainConfigurationFailureHelper$")
			command.Env = append(os.Environ(), "INFRA_EXPIRY_CONFIGURATION_TEST=1", "BUSINESS_TIMEZONE=Asia/Shanghai", tc.variable+"="+tc.value)
			out, err := command.CombinedOutput()
			if err == nil {
				t.Fatal("invalid configuration started successfully")
			}
			logs := string(out)
			if strings.Count(logs, "\n") != 1 || !strings.Contains(logs, "level=ERROR msg=启动失败 ") || !strings.Contains(logs, "stage=configuration") {
				t.Fatalf("configuration failure bypassed the startup diagnostic: %s", logs)
			}
			location := time.FixedZone("Shanghai", 8*60*60)
			if tc.variable == "BUSINESS_TIMEZONE" {
				location = time.UTC
				if !strings.Contains(logs, "timezone=UTC timezone_fallback=true") {
					t.Fatalf("invalid timezone must identify its fallback: %s", logs)
				}
			}
			loggedAt, parseErr := time.ParseInLocation(logTimeLayout, logs[:23], location)
			if parseErr != nil || time.Since(loggedAt).Abs() > 10*time.Second {
				t.Fatalf("wrong diagnostic timestamp: %s", logs)
			}
			if !strings.Contains(logs, tc.variable) || strings.Contains(logs, "private-invalid-") || strings.Contains(logs, "启动完成") {
				t.Fatalf("configuration failure lost its cause or exposed its value: %s", logs)
			}
		})
	}
}

func TestRunWithInvalidConfigurationLogsFailureBeforeInitialization(t *testing.T) {
	var out bytes.Buffer
	if err := runWithConfig(context.Background(), platform.Config{JobsWorkers: -1}, nil, &out); err == nil {
		t.Fatal("invalid configuration was accepted")
	}
	logs := out.String()
	if strings.Count(logs, "msg=启动失败 ") != 1 || !strings.Contains(logs, "stage=configuration") || strings.Contains(logs, "开始准备数据库") {
		t.Fatalf("validation did not emit a single startup failure: %s", logs)
	}
}

func startupFixture(t *testing.T) platform.Config {
	t.Helper()
	return platform.Config{DataDir: t.TempDir(), Address: "127.0.0.1:0", Version: "0.2.0",
		OperatorUsername: "fixture-owner", OperatorPassword: "fixture-only-password-123",
		PublicOrigin: "https://expiry.example.com", BusinessTimezone: "Asia/Shanghai"}
}

func TestStartupDistinguishesNewDatabaseFromRestart(t *testing.T) {
	cfg := startupFixture(t)
	fresh := captureServerLifecycle(t, cfg)
	for _, event := range []string{"首次初始化数据库", "数据库初始化完成并通过校验", "登录身份检查完成", "后台任务启动成功"} {
		if !strings.Contains(fresh, `msg=`+event) {
			t.Fatalf("missing initialization stage %s: %s", event, fresh)
		}
	}
	if strings.Count(fresh, `msg=开始执行数据库迁移 `) != 8 || strings.Count(fresh, `msg=数据库迁移执行成功 `) != 8 {
		t.Fatalf("must report every migration once: %s", fresh)
	}
	if strings.Contains(fresh, "数据库快照") || strings.Contains(fresh, "CREATE TABLE") {
		t.Fatalf("fresh install must not claim an upgrade backup or expose SQL: %s", fresh)
	}
	restarted := captureServerLifecycle(t, cfg)
	if !strings.Contains(restarted, `msg=数据库已是最新版本，无需迁移 schema=8`) {
		t.Fatalf("restart was not identified: %s", restarted)
	}
	for _, event := range []string{"首次初始化数据库", "开始执行数据库迁移", "开始生成升级前数据库快照"} {
		if strings.Contains(restarted, event) {
			t.Fatalf("restart incorrectly reported %s: %s", event, restarted)
		}
	}
}

func createSchemaSeven(t *testing.T, cfg platform.Config, expiry string) {
	t.Helper()
	old := fstest.MapFS{}
	entries, err := migrations.Files.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() < "000008" {
			data, err := migrations.Files.ReadFile(entry.Name())
			if err != nil {
				t.Fatal(err)
			}
			old[entry.Name()] = &fstest.MapFile{Data: data}
		}
	}
	db, err := sql.Open("sqlite", filepath.Join(cfg.DataDir, "app.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store, err := database.NewStore(database.DialectSQLite3, "goose_db_version")
	if err != nil {
		t.Fatal(err)
	}
	provider, err := goose.NewProvider("", db, old, goose.WithStore(store), goose.WithDisableGlobalRegistry(true))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = provider.Up(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("CREATE TABLE migration_digests(version INTEGER PRIMARY KEY,sha256 TEXT NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	for name, file := range old {
		version, _ := strconv.ParseInt(strings.SplitN(name, "_", 2)[0], 10, 64)
		if _, err = db.Exec("INSERT INTO migration_digests VALUES(?,?)", version, fmt.Sprintf("%x", sha256.Sum256(file.Data))); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = db.Exec("INSERT INTO domains(name,expires_on,created_at,updated_at) VALUES('private-fixture.example',?,'stamp','stamp')", expiry); err != nil {
		t.Fatal(err)
	}
}

func TestStartupLogsActualUpgradeAndSnapshotBeforeMigration(t *testing.T) {
	cfg := startupFixture(t)
	createSchemaSeven(t, cfg, "2030-12-11")
	logs := captureServerLifecycle(t, cfg)
	previous := -1
	for _, event := range []string{"数据库需要升级", "开始生成升级前数据库快照", "升级前数据库快照生成成功", "开始执行数据库迁移", "数据库迁移执行成功", "数据库升级完成并通过校验", "HTTP 服务开始监听"} {
		at := strings.Index(logs, event)
		if at <= previous {
			t.Fatalf("missing or out-of-order stage %s: %s", event, logs)
		}
		previous = at
	}
	if !strings.Contains(logs, "from_schema=7 to_schema=8") || !strings.Contains(logs, "migration=000008_expiry_instants.sql") || !strings.Contains(logs, "duration_ms=") {
		t.Fatalf("upgrade evidence missing: %s", logs)
	}
	files, _ := filepath.Glob(filepath.Join(cfg.DataDir, "backups", "schema-000007-to-000008-*.sqlite"))
	if len(files) != 1 || !strings.Contains(logs, filepath.Base(files[0])) {
		t.Fatalf("snapshot claim does not match real file: %s", logs)
	}
	for _, private := range []string{cfg.DataDir, "private-fixture.example", "UPDATE domains SET", cfg.OperatorPassword} {
		if strings.Contains(logs, private) {
			t.Fatal("startup exposed private data or SQL")
		}
	}
	db, err := sql.Open("sqlite", filepath.Join(cfg.DataDir, "app.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var expiry string
	if err = db.QueryRow("SELECT expires_on FROM domains").Scan(&expiry); err != nil || expiry != "2030-12-11T15:59:59.000000000Z" {
		t.Fatal(expiry, err)
	}
}

func TestStartupFailedMigrationDoesNotLogSuccessOrExposeValues(t *testing.T) {
	cfg := startupFixture(t)
	createSchemaSeven(t, cfg, "private-invalid-expiry")
	var out bytes.Buffer
	if err := runWithConfig(context.Background(), cfg, nil, &out); err == nil {
		t.Fatal("invalid migration succeeded")
	} else if strings.Contains(err.Error(), "rolled back") {
		t.Fatal("migration error claimed rollback without evidence")
	}
	logs := out.String()
	if strings.Count(logs, `msg=启动失败 `) != 1 || !strings.Contains(logs, "stage=database_migration") || !strings.Contains(logs, "migration=000008_expiry_instants.sql") {
		t.Fatalf("failed migration has no precise diagnostic: %s", logs)
	}
	for _, forbidden := range []string{"数据库迁移执行成功", "数据库升级完成并通过校验", "HTTP 服务开始监听", "private-invalid-expiry", "UPDATE domains SET", "已回滚"} {
		if strings.Contains(logs, forbidden) {
			t.Fatalf("failure logged misleading or private content: %s", logs)
		}
	}
	db, err := sql.Open("sqlite", filepath.Join(cfg.DataDir, "app.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var schema int
	if err = db.QueryRow("SELECT max(version_id) FROM goose_db_version WHERE is_applied=1").Scan(&schema); err != nil || schema != 7 {
		t.Fatal(schema, err)
	}
}

func TestStartupRejectsHistoryOrSnapshotFailureBeforeExecutingMigrations(t *testing.T) {
	for _, stage := range []string{"database_history", "database_backup"} {
		t.Run(stage, func(t *testing.T) {
			cfg := startupFixture(t)
			createSchemaSeven(t, cfg, "2030-12-11")
			if stage == "database_history" {
				db, err := sql.Open("sqlite", filepath.Join(cfg.DataDir, "app.sqlite"))
				if err != nil {
					t.Fatal(err)
				}
				_, err = db.Exec("UPDATE migration_digests SET sha256=? WHERE version=7", strings.Repeat("0", 64))
				db.Close()
				if err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(filepath.Join(cfg.DataDir, "backups"), []byte("not a directory"), 0600); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			if err := runWithConfig(context.Background(), cfg, nil, &out); err == nil {
				t.Fatal("unsafe startup succeeded")
			}
			logs := out.String()
			if strings.Count(logs, "msg=启动失败 ") != 1 || !strings.Contains(logs, "stage="+stage) {
				t.Fatalf("wrong failure stage: %s", logs)
			}
			for _, forbidden := range []string{"开始执行数据库迁移", "数据库升级完成", "HTTP 服务开始监听", cfg.DataDir} {
				if strings.Contains(logs, forbidden) {
					t.Fatalf("unsafe or misleading startup output: %s", logs)
				}
			}
		})
	}
}
