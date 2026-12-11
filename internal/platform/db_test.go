package platform

import (
	"context"
	"database/sql"
	"github.com/mengdebiao/infra-expiry/migrations"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/database"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func TestDirectoryLockForeignKeysAndBackup(t *testing.T) {
	c := Config{DataDir: t.TempDir()}
	db, close, e := Open(context.Background(), c)
	if e != nil {
		t.Fatal(e)
	}
	defer close()
	if _, other, e := Open(context.Background(), c); e == nil {
		other()
		t.Fatal("allowed concurrent directory owner")
	}
	if _, e = db.Exec("INSERT INTO domains(name,group_id,created_at,updated_at) VALUES('example.com',999,'x','x')"); e == nil {
		t.Fatal("foreign key not enforced")
	}
	if _, e = db.Exec("INSERT INTO groups(name,created_at,updated_at) VALUES('kept','x','x')"); e != nil {
		t.Fatal(e)
	}
	path, e := createBackup(context.Background(), db, c.DataDir, 2, 2)
	if e != nil {
		t.Fatal(e)
	}
	close()
	b, e := sql.Open("sqlite", path)
	if e != nil {
		t.Fatal(e)
	}
	defer b.Close()
	var name string
	if e = b.QueryRow("SELECT name FROM groups").Scan(&name); e != nil || name != "kept" {
		t.Fatalf("inconsistent backup %s %v", name, e)
	}
	info, e := os.Stat(path)
	if e != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("backup permission %v %v", info, e)
	}
}
func TestUpgradeBacksUpAndRejectsOldOrChangedMigrations(t *testing.T) {
	ctx := context.Background()
	c := Config{DataDir: t.TempDir()}
	one := fstest.MapFS{"000001_a.sql": {Data: []byte("-- +goose Up\nCREATE TABLE sample(id INTEGER);\n-- +goose Down\nDROP TABLE sample;\n")}}
	two := fstest.MapFS{"000001_a.sql": one["000001_a.sql"], "000002_b.sql": {Data: []byte("-- +goose Up\nALTER TABLE sample ADD COLUMN value TEXT;\n-- +goose Down\nSELECT 1;\n")}}
	db, close, e := openWithMigrations(ctx, c, one)
	if e != nil {
		t.Fatal(e)
	}
	db.Exec("INSERT INTO sample(id) VALUES(7)")
	close()
	_, close, e = openWithMigrations(ctx, c, two)
	if e != nil {
		t.Fatal(e)
	}
	close()
	files, _ := filepath.Glob(filepath.Join(c.DataDir, "backups", "*.sqlite"))
	if len(files) != 1 {
		t.Fatal(files)
	}
	if _, close, e = openWithMigrations(ctx, c, one); e == nil {
		close()
		t.Fatal("old binary accepted newer schema")
	}
	changed := fstest.MapFS{"000001_a.sql": {Data: []byte("-- +goose Up\nCREATE TABLE changed(id INTEGER);\n")}, "000002_b.sql": two["000002_b.sql"]}
	if _, close, e = openWithMigrations(ctx, c, changed); e == nil {
		close()
		t.Fatal("changed migration accepted")
	} else if !strings.Contains(e.Error(), "digest mismatch") {
		t.Fatal(e)
	}
}
func TestConfigNoDefaultPasswordAndStrictOrigin(t *testing.T) {
	c, e := (Config{}).Validate()
	if e != nil {
		t.Fatal(e)
	}
	if c.OperatorPassword != "" || c.Address != "127.0.0.1:8081" || c.JobsWorkers != 2 {
		t.Fatal(c)
	}
	for _, origin := range []string{"http://example.com", "https://example.com"} {
		c, e = (Config{PublicOrigin: origin}).Validate()
		if e != nil || c.CookieSecure != strings.HasPrefix(origin, "https:") {
			t.Fatalf("cookie security must follow public origin %s: secure=%v err=%v", origin, c.CookieSecure, e)
		}
	}
}

func TestSchemaTwoRenewalUpgradePreservesHistory(t *testing.T) {
	ctx := context.Background()
	cfg := Config{DataDir: t.TempDir()}
	old := fstest.MapFS{}
	for _, name := range []string{"000001_core.sql", "000002_automation.sql"} {
		data, e := migrations.Files.ReadFile(name)
		if e != nil {
			t.Fatal(e)
		}
		old[name] = &fstest.MapFile{Data: data}
	}
	db, closeDB, e := openWithMigrations(ctx, cfg, old)
	if e != nil {
		t.Fatal(e)
	}
	for _, q := range []string{"INSERT INTO domains(id,name,expiry_mode,expires_on,detected_expires_on,created_at,updated_at) VALUES(1,'migration.example','automatic','2030-01-01','2031-01-01','old','old'),(2,'manual.example','manual','2030-01-01','2032-01-01','old','old'),(3,'fallback.example','automatic','2030-01-01',NULL,'old','old')", "INSERT INTO servers(id,name,created_at,updated_at) VALUES(1,'legacy','old','old')", "INSERT INTO server_renewals(id,server_id,previous_expires_on,expires_on,price,currency,created_at) VALUES(9,1,NULL,'2030-01-01','0','CNY','first'),(11,1,'2030-01-01','2031-01-01','39.90','USD','second')"} {
		if _, e = db.Exec(q); e != nil {
			t.Fatal(e)
		}
	}
	closeDB()
	db, closeDB, e = Open(ctx, cfg)
	if e != nil {
		t.Fatal(e)
	}
	defer closeDB()
	var n int
	if e = db.QueryRow("SELECT count(*) FROM server_renewals WHERE renewed_on IS NULL AND ((id=9 AND price='0' AND created_at='first' AND updated_at='first') OR (id=11 AND price='39.90' AND created_at='second' AND updated_at='second'))").Scan(&n); e != nil || n != 2 {
		t.Fatal(n, e)
	}
	var current, source string
	for id, want := range map[int]string{1: "2031-01-01T15:59:59.000000000Z", 2: "2030-01-01T15:59:59.000000000Z", 3: "2030-01-01T15:59:59.000000000Z"} {
		if e = db.QueryRow("SELECT expires_on,expiry_source FROM domains WHERE id=?", id).Scan(&current, &source); e != nil || current != want {
			t.Fatal(id, current, source, e)
		}
	}
	if e = integrity(ctx, db); e != nil {
		t.Fatal(e)
	}
	files, _ := filepath.Glob(filepath.Join(cfg.DataDir, "backups", "schema-000002-to-000008-*.sqlite"))
	if len(files) != 1 {
		t.Fatal(files)
	}
}

func TestRenewalMigrationDownRejectsWithoutChangingSchema(t *testing.T) {
	ctx := context.Background()
	cfg := Config{DataDir: t.TempDir()}
	old := fstest.MapFS{}
	for _, name := range []string{"000001_core.sql", "000002_automation.sql", "000003_renewal_lifecycle.sql"} {
		data, err := migrations.Files.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		old[name] = &fstest.MapFile{Data: data}
	}
	db, closeDB, e := openWithMigrations(ctx, cfg, old)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("INSERT INTO domains(name,expires_on,expiry_source,created_at,updated_at) VALUES('down.example','2030-01-01','renewal','old','old')"); e != nil {
		t.Fatal(e)
	}
	base, e := database.NewStore(database.DialectSQLite3, "goose_db_version")
	if e != nil {
		t.Fatal(e)
	}
	digests, _, e := migrationDigests(old)
	if e != nil {
		t.Fatal(e)
	}
	provider, e := goose.NewProvider("", db, old, goose.WithStore(&digestStore{Store: base, digests: digests}), goose.WithDisableGlobalRegistry(true))
	if e != nil {
		t.Fatal(e)
	}
	if _, e = provider.Down(ctx); e == nil {
		t.Fatal("irreversible migration Down falsely succeeded")
	} else if !strings.Contains(e.Error(), "schema3 downgrade is unsupported") {
		t.Fatalf("unexpected Down failure: %v", e)
	}
	version, e := provider.GetDBVersion(ctx)
	if e != nil || version != 3 {
		t.Fatal("Down changed schema version", version, e)
	}
	if _, e = inspectHistory(ctx, db, digests, 3); e != nil {
		t.Fatal("Down damaged migration ledger", e)
	}
	closeDB()
	db, closeDB, e = openWithMigrations(ctx, cfg, old)
	if e != nil {
		t.Fatal("Open after rejected Down", e)
	}
	defer closeDB()
	var expiry, source string
	if e = db.QueryRow("SELECT expires_on,expiry_source FROM domains WHERE name='down.example'").Scan(&expiry, &source); e != nil || expiry != "2030-01-01" || source != "renewal" {
		t.Fatal("Down changed data", expiry, source, e)
	}
}

// Catches data/default loss and accidental cache/history rewrites during the schema3 upgrade.
func TestSchema4UpgradePreservesAssetsHistoryAndCache(t *testing.T) {
	ctx := context.Background()
	cfg := Config{DataDir: t.TempDir()}
	old := fstest.MapFS{}
	for _, name := range []string{"000001_core.sql", "000002_automation.sql", "000003_renewal_lifecycle.sql"} {
		data, e := migrations.Files.ReadFile(name)
		if e != nil {
			t.Fatal(e)
		}
		old[name] = &fstest.MapFile{Data: data}
	}
	db, closeDB, e := openWithMigrations(ctx, cfg, old)
	if e != nil {
		t.Fatal(e)
	}
	for _, q := range []string{
		"INSERT INTO domains(id,name,expires_on,expiry_source,auto_check,reminder_enabled,created_at,updated_at) VALUES(1,'migration.example','2030-01-01','renewal',0,0,'before','before')",
		"INSERT INTO servers(id,name,provider,expires_on,reminder_enabled,created_at,updated_at) VALUES(1,'migration server','custom provider','2031-01-01',0,'before','before')",
		"INSERT INTO domain_renewals(id,domain_id,expires_on,currency,notes,created_at,updated_at) VALUES(7,1,'2030-01-01','CNY','preserved','before','before')",
		"INSERT INTO server_renewals(id,server_id,expires_on,currency,notes,created_at,updated_at) VALUES(8,1,'2031-01-01','USD','preserved','before','before')",
		`INSERT INTO renewal_requests(request_key,domain_id,request_hash,response_json) VALUES('fixture',1,'hash','{"id":7,"notes":"original"}')`,
	} {
		if _, e = db.Exec(q); e != nil {
			t.Fatal(e)
		}
	}
	closeDB()
	// Keep this regression specifically on the irreversible schema4 migration.
	current := fstest.MapFS{}
	for name, file := range old {
		current[name] = file
	}
	data4, e := migrations.Files.ReadFile("000004_asset_management.sql")
	if e != nil {
		t.Fatal(e)
	}
	current["000004_asset_management.sql"] = &fstest.MapFile{Data: data4}
	db, closeDB, e = openWithMigrations(ctx, cfg, current)
	if e != nil {
		t.Fatal(e)
	}
	defer closeDB()
	var schema int
	if e = db.QueryRow("SELECT max(version_id) FROM goose_db_version WHERE is_applied=1").Scan(&schema); e != nil || schema != 4 {
		t.Fatal("schema4 missing", schema, e)
	}
	var n int
	for _, q := range []string{
		"SELECT count(*) FROM domains WHERE id=1 AND name='migration.example' AND expires_on='2030-01-01' AND expiry_source='renewal' AND provider='' AND management_url='' AND management_status='active' AND auto_check=0 AND reminder_enabled=0 AND updated_at='before'",
		"SELECT count(*) FROM servers WHERE id=1 AND provider='custom provider' AND management_url='' AND management_status='active' AND reminder_enabled=0 AND updated_at='before'",
		"SELECT count(*) FROM domain_renewals WHERE id=7 AND notes='preserved'",
		"SELECT count(*) FROM server_renewals WHERE id=8 AND notes='preserved'",
		`SELECT count(*) FROM renewal_requests WHERE request_key='fixture' AND request_hash='hash' AND response_json='{"id":7,"notes":"original"}'`,
	} {
		if e = db.QueryRow(q).Scan(&n); e != nil || n != 1 {
			t.Fatal("upgrade lost fixture", n, e)
		}
	}
	if _, e = db.Exec("UPDATE domains SET management_status='invalid'"); e == nil {
		t.Fatal("missing state CHECK")
	}
	snapshots, _ := filepath.Glob(filepath.Join(cfg.DataDir, "backups", "schema-000003-to-000004-*.sqlite"))
	if len(snapshots) != 1 {
		t.Fatal("missing pre-upgrade snapshot")
	}
	base, e := database.NewStore(database.DialectSQLite3, "goose_db_version")
	if e != nil {
		t.Fatal(e)
	}
	digests, latest, e := migrationDigests(current)
	if e != nil {
		t.Fatal(e)
	}
	p, e := goose.NewProvider("", db, current, goose.WithStore(&digestStore{Store: base, digests: digests}), goose.WithDisableGlobalRegistry(true))
	if e != nil {
		t.Fatal(e)
	}
	if _, e = p.Down(ctx); e == nil || !strings.Contains(e.Error(), "schema4 downgrade is unsupported") {
		t.Fatal("schema4 Down not protected", e)
	}
	if version, e := p.GetDBVersion(ctx); e != nil || version != 4 {
		t.Fatal("Down damaged schema", version, e)
	}
	if _, e = inspectHistory(ctx, db, digests, latest); e != nil {
		t.Fatal(e)
	}
}
