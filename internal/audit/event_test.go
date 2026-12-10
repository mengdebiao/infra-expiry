package audit_test

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mengdebiao/infra-expiry/internal/audit"
	"github.com/mengdebiao/infra-expiry/internal/platform"
)

func TestEventSourceAndTransaction(t *testing.T) {
	db, closeDB, err := platform.Open(context.Background(), platform.Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer closeDB()
	write := func(ctx context.Context, action string, commit bool) {
		t.Helper()
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if err := audit.Write(ctx, tx, "asset", action, "domain", 1, "Fixture operation", "succeeded"); err != nil {
			t.Fatal(err)
		}
		if commit {
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
		}
	}
	write(context.Background(), "background", true)
	write(context.Background(), "rollback", false)
	middleware, err := audit.Middleware("")
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/", nil)
	r.RemoteAddr = "192.0.2.9:1234"
	middleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { write(r.Context(), "request", true) })).ServeHTTP(httptest.NewRecorder(), r)
	for _, tc := range []struct{ action, source, ip string }{{"background", "system", ""}, {"request", "request", "192.0.2.9"}} {
		var source string
		var ip sql.NullString
		if err := db.QueryRow("SELECT source,client_ip FROM events WHERE action=?", tc.action).Scan(&source, &ip); err != nil {
			t.Fatal(err)
		}
		if source != tc.source || ip.String != tc.ip || (tc.ip == "" && ip.Valid) {
			t.Fatal(source, ip)
		}
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM events").Scan(&count); err != nil || count != 2 {
		t.Fatal(count, err)
	}
}
