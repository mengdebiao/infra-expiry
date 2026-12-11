package platform

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/mengdebiao/infra-expiry/migrations"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/database"
)

// The upgrade must preserve assets and convert dates in the configured IANA zone.
func TestExpiryUpgradePreservesDataAndUsesBusinessTimezone(t *testing.T) {
	for _, tc := range []struct{ zone, date, want string }{
		{"Asia/Shanghai", "2030-12-11", "2030-12-11T15:59:59.000000000Z"},
		{"America/New_York", "2030-07-15", "2030-07-16T03:59:59.000000000Z"},
		{"America/New_York", "2030-12-11", "2030-12-12T04:59:59.000000000Z"},
	} {
		t.Run(tc.zone+tc.date, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			cfg := Config{DataDir: t.TempDir(), BusinessTimezone: tc.zone}
			old := fstest.MapFS{}
			entries, _ := migrations.Files.ReadDir(".")
			for _, entry := range entries {
				if entry.Name() < "000008" {
					data, _ := migrations.Files.ReadFile(entry.Name())
					old[entry.Name()] = &fstest.MapFile{Data: data}
				}
			}
			db, closeDB, err := openWithMigrations(ctx, cfg, old)
			if err != nil {
				t.Fatal(err)
			}
			for _, query := range []string{
				"INSERT INTO domains(id,name,expires_on,detected_expires_on,created_at,updated_at) VALUES(1,'upgrade.example',?,?, 'stamp','stamp')",
				"INSERT INTO servers(id,name,expires_on,purchased_on,created_at,updated_at) VALUES(1,'server',? ,?,'stamp','stamp')",
				"INSERT INTO domain_renewals(domain_id,expires_on,previous_expires_on,currency,created_at,updated_at) VALUES(1,?,?,'CNY','stamp','stamp')",
				"INSERT INTO server_renewals(server_id,expires_on,previous_expires_on,currency,created_at,updated_at) VALUES(1,?,?,'CNY','stamp','stamp')",
			} {
				if _, err = db.Exec(query, tc.date, tc.date); err != nil {
					t.Fatal(err)
				}
			}
			if _, err = db.Exec("UPDATE notification_config SET encrypted_key='preserved-key'"); err != nil {
				t.Fatal(err)
			}
			if _, err = db.Exec("INSERT INTO jobs(id,kind,resource_type,resource_id,resource_version,available_ns,created_at,updated_at) VALUES(1,'notification.reminder','domains',1,?,0,'stamp','stamp')", tc.date); err != nil {
				t.Fatal(err)
			}
			if _, err = db.Exec("INSERT INTO notification_deliveries(resource_type,resource_id,expiry_version,business_day,job_id,title,body,created_at,updated_at) VALUES('domains',1,?,?,1,'Reminder','Preserved body','stamp','stamp')", tc.date, tc.date); err != nil {
				t.Fatal(err)
			}
			if _, err = db.Exec(`INSERT INTO renewal_requests(request_key,domain_id,request_hash,response_json) VALUES('original-request',1,'original-hash','{"expires_on":"original-date"}')`); err != nil {
				t.Fatal(err)
			}
			closeDB()
			db, closeDB, err = Open(ctx, cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer closeDB()
			for _, table := range []string{"domains", "servers", "domain_renewals", "server_renewals"} {
				var got string
				if err = db.QueryRow("SELECT expires_on FROM " + table + " WHERE id=1").Scan(&got); err != nil || got != tc.want {
					t.Fatalf("%s expiry=%s, want %s: %v", table, got, tc.want, err)
				}
			}
			var purchased, key string
			if err = db.QueryRow("SELECT purchased_on FROM servers").Scan(&purchased); err != nil || purchased != tc.date {
				t.Fatal(purchased, err)
			}
			if err = db.QueryRow("SELECT encrypted_key FROM notification_config").Scan(&key); err != nil || key != "preserved-key" {
				t.Fatal(key, err)
			}
			var deliveryVersion, jobVersion, businessDay, receipt string
			if err = db.QueryRow("SELECT expiry_version,business_day FROM notification_deliveries").Scan(&deliveryVersion, &businessDay); err != nil || deliveryVersion != tc.want || businessDay != tc.date {
				t.Fatal(deliveryVersion, businessDay, err)
			}
			if err = db.QueryRow("SELECT resource_version FROM jobs").Scan(&jobVersion); err != nil || jobVersion != tc.want {
				t.Fatal(jobVersion, err)
			}
			if err = db.QueryRow("SELECT response_json FROM renewal_requests").Scan(&receipt); err != nil || receipt != `{"expires_on":"original-date"}` {
				t.Fatal(receipt, err)
			}
			files, _ := filepath.Glob(filepath.Join(cfg.DataDir, "backups", "schema-000007-to-000008-*.sqlite"))
			if len(files) != 1 {
				t.Fatalf("missing pre-upgrade snapshot: %v", files)
			}
			if err = integrity(ctx, db); err != nil {
				t.Fatal(err)
			}
			// Restore the actual upgrade snapshot to a separate instance, then
			// upgrade again: the source backup and original instance stay intact.
			backup, err := readOnlySnapshot(files[0])
			if err != nil {
				t.Fatal(err)
			}
			var oldExpiry string
			if err = backup.QueryRow("SELECT expires_on FROM domains").Scan(&oldExpiry); err != nil || oldExpiry != tc.date {
				t.Fatal("snapshot did not preserve pre-upgrade date", oldExpiry, err)
			}
			backup.Close()
			restoredCfg := Config{DataDir: t.TempDir(), BusinessTimezone: tc.zone}
			data, err := os.ReadFile(files[0])
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(restoredCfg.DataDir, "app.sqlite"), data, 0600); err != nil {
				t.Fatal(err)
			}
			restored, closeRestored, err := Open(ctx, restoredCfg)
			if err != nil {
				t.Fatal(err)
			}
			defer closeRestored()
			for _, query := range []string{
				"SELECT expires_on FROM domains", "SELECT expires_on FROM servers",
				"SELECT expires_on FROM domain_renewals", "SELECT expires_on FROM server_renewals",
				"SELECT expiry_version FROM notification_deliveries", "SELECT resource_version FROM jobs",
			} {
				var got string
				if err = restored.QueryRow(query).Scan(&got); err != nil || got != tc.want {
					t.Fatal(query, got, err)
				}
			}
			if err = restored.QueryRow("SELECT encrypted_key FROM notification_config").Scan(&key); err != nil || key != "preserved-key" {
				t.Fatal(key, err)
			}
			if err = restored.QueryRow("SELECT response_json FROM renewal_requests").Scan(&receipt); err != nil || receipt != `{"expires_on":"original-date"}` {
				t.Fatal(receipt, err)
			}
		})
	}
}

func TestExpiryMigrationDownRejectsWithoutChangingDataOrVersion(t *testing.T) {
	ctx := context.Background()
	db, closeDB, err := Open(ctx, Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer closeDB()
	const expiry = "2030-12-11T05:10:30.123456789Z"
	if _, err = db.Exec("INSERT INTO domains(name,expires_on,created_at,updated_at) VALUES('down.example',?,'stamp','stamp')", expiry); err != nil {
		t.Fatal(err)
	}
	base, err := database.NewStore(database.DialectSQLite3, "goose_db_version")
	if err != nil {
		t.Fatal(err)
	}
	digests, latest, err := migrationDigests(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	p, err := goose.NewProvider("", db, migrations.Files, goose.WithStore(&digestStore{Store: base, digests: digests}), goose.WithDisableGlobalRegistry(true))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.Down(ctx); err == nil || !strings.Contains(err.Error(), "schema8 downgrade is unsupported") {
		t.Fatal("unexpected downgrade result", err)
	}
	version, err := inspectHistory(ctx, db, digests, latest)
	if err != nil || version != 8 {
		t.Fatal("downgrade changed migration ledger", version, err)
	}
	var got string
	if err = db.QueryRow("SELECT expires_on FROM domains").Scan(&got); err != nil || got != expiry {
		t.Fatal("downgrade changed expiry", got, err)
	}
}

// Failure after the first table update must roll back every changed expiry.
func TestExpiryUpgradeFailureRollsBackAllAssetChanges(t *testing.T) {
	ctx := context.Background()
	cfg := Config{DataDir: t.TempDir(), BusinessTimezone: "Asia/Shanghai"}
	old := fstest.MapFS{}
	entries, _ := migrations.Files.ReadDir(".")
	for _, entry := range entries {
		if entry.Name() < "000008" {
			data, _ := migrations.Files.ReadFile(entry.Name())
			old[entry.Name()] = &fstest.MapFile{Data: data}
		}
	}
	db, closeDB, err := openWithMigrations(ctx, cfg, old)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO domains(name,expires_on,created_at,updated_at) VALUES('rollback.example','2030-12-11','stamp','stamp'); INSERT INTO servers(name,expires_on,created_at,updated_at) VALUES('invalid','not-a-date','stamp','stamp')"); err != nil {
		t.Fatal(err)
	}
	closeDB()
	if _, _, err = Open(ctx, cfg); err == nil {
		t.Fatal("malformed expiry silently migrated")
	}
	db, closeDB, err = openWithMigrations(ctx, cfg, old)
	if err != nil {
		t.Fatal(err)
	}
	defer closeDB()
	var expiry string
	if err = db.QueryRow("SELECT expires_on FROM domains").Scan(&expiry); err != nil || expiry != "2030-12-11" {
		t.Fatalf("partial migration leaked: %s: %v", expiry, err)
	}
	var version int
	if err = db.QueryRow("SELECT max(version_id) FROM goose_db_version WHERE is_applied=1").Scan(&version); err != nil || version != 7 {
		t.Fatal(version, err)
	}
}
