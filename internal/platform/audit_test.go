package platform

import (
	"context"
	"database/sql"
	"testing"
	"testing/fstest"

	"github.com/mengdebiao/infra-expiry/migrations"
)

func TestEventSourceUpgradePreservesUnobservedHistory(t *testing.T) {
	cfg := Config{DataDir: t.TempDir()}
	old := fstest.MapFS{}
	entries, err := migrations.Files.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() >= "000007" {
			continue
		}
		body, err := migrations.Files.ReadFile(entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		old[entry.Name()] = &fstest.MapFile{Data: body}
	}
	db, closeDB, err := openWithMigrations(context.Background(), cfg, old)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec("INSERT INTO events(category,action,resource_type,message,outcome,created_at) VALUES('asset','create','domain','Retained event','succeeded','2026-12-10T00:00:00Z')")
	if err != nil {
		t.Fatal(err)
	}
	closeDB()
	db, closeDB, err = Open(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer closeDB()
	var source, ip sql.NullString
	var message string
	if err := db.QueryRow("SELECT source,client_ip,message FROM events").Scan(&source, &ip, &message); err != nil {
		t.Fatal(err)
	}
	if source.Valid || ip.Valid || message != "Retained event" {
		t.Fatal("history altered", source, ip, message)
	}
}

func TestTrustedProxiesEnvironmentValidation(t *testing.T) {
	t.Setenv("TRUSTED_PROXIES", "192.0.2.1,2001:db8::/64")
	cfg, err := FromEnv("test")
	if err != nil || cfg.TrustedProxies != "192.0.2.1,2001:db8::/64" {
		t.Fatal(cfg, err)
	}
	t.Setenv("TRUSTED_PROXIES", "*")
	cfg, err = FromEnv("test")
	if err != nil || cfg.TrustedProxies != "*" {
		t.Fatal("trust-all mode rejected", err)
	}
	t.Setenv("TRUSTED_PROXIES", "https://proxy.example.test")
	if _, err := FromEnv("test"); err == nil {
		t.Fatal("invalid proxy configuration accepted")
	}
}
