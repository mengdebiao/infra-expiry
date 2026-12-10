package main

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/mengdebiao/infra-expiry/internal/app"
	"github.com/mengdebiao/infra-expiry/internal/platform"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalResetRequiresPrivateFileAndRevokesSessions(t *testing.T) {
	cfg := platform.Config{DataDir: t.TempDir(), OperatorUsername: "owner", OperatorPassword: "initial-password-123"}
	a, e := app.New(cfg)
	if e != nil {
		t.Fatal(e)
	}
	_, e = a.DB.Exec("INSERT INTO sessions(token_hash,expires_at,created_at) VALUES(?,?,?)", strings.Repeat("a", 64), "2099-01-01T00:00:00Z", "2026-12-09T00:00:00Z")
	if e != nil {
		t.Fatal(e)
	}
	a.Close()
	file := filepath.Join(t.TempDir(), "password")
	if e = os.WriteFile(file, []byte("new-password-private-456\n"), 0644); e != nil {
		t.Fatal(e)
	}
	var out bytes.Buffer
	if e = runWithConfig(context.Background(), cfg, []string{"reset-password", "--password-file", file}, &out); e == nil {
		t.Fatal("accepted public secret file")
	}
	os.Chmod(file, 0600)
	if e = runWithConfig(context.Background(), cfg, []string{"reset-password", "--password-file", file}, &out); e != nil {
		t.Fatal(e)
	}
	a, e = app.New(cfg)
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	var count int
	if e = a.DB.QueryRow("SELECT count(*) FROM sessions").Scan(&count); e != nil || count != 0 {
		t.Fatalf("sessions %d %v", count, e)
	}
	if strings.Contains(out.String(), "new-password-private") {
		t.Fatal("password exposed in output")
	}
}
func TestCompleteMaintenanceCommands(t *testing.T) {
	cfg := platform.Config{DataDir: t.TempDir(), OperatorUsername: "owner", OperatorPassword: "initial-password-123"}
	a, err := app.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	a.Close()
	dir := t.TempDir()
	if err = os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err = runWithConfig(context.Background(), cfg, []string{"status"}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "current") {
		t.Fatal("missing schema status")
	}
	out.Reset()
	if err = runWithConfig(context.Background(), cfg, []string{"backup", "--output-dir", dir, "--keep", "2"}, &out); err != nil {
		t.Fatal(err)
	}
	var report platform.BackupReport
	if err = json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err = runWithConfig(context.Background(), cfg, []string{"verify-backup", "--archive", report.Archive}, &out); err != nil {
		t.Fatal(err)
	}
	dest := cfg
	dest.DataDir = filepath.Join(t.TempDir(), "restore")
	out.Reset()
	if err = runWithConfig(context.Background(), dest, []string{"restore", "--archive", report.Archive}, &out); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err = runWithConfig(context.Background(), dest, []string{"storage"}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "available_bytes") {
		t.Fatal("missing available capacity")
	}
	for _, args := range [][]string{{"backup"}, {"backup", "--output-dir", dir, "--keep", "-1"}, {"backup", "--output-dir", dir, "extra"}, {"restore"}, {"verify-backup"}, {"storage", "extra"}, {"status", "extra"}} {
		out.Reset()
		if err = runWithConfig(context.Background(), cfg, args, &out); err == nil {
			t.Fatalf("accepted invalid args: %v", args)
		}
	}
}
