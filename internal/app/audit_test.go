package app

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mengdebiao/infra-expiry/internal/platform"
)

func TestOperationEventsRecordRequestIP(t *testing.T) {
	c := setup(t)
	c.login("a-secure-password-123")
	c.request("POST", "/api/v1/groups", map[string]any{"name": "Audit fixture"}, 201)
	c.request("PATCH", "/api/v1/settings/preferences", map[string]any{"default_remind_days": 14}, 200)
	rows := data(c.request("GET", "/api/v1/events", nil, 200))["list"].([]any)
	if len(rows) < 3 {
		t.Fatal("missing operation events", rows)
	}
	for _, value := range rows {
		row := value.(map[string]any)
		if row["source"] != "request" || row["client_ip"] != "127.0.0.1" {
			t.Fatalf("operation event lost request source: %v", row)
		}
	}
}

func TestOperationEventsRecordFirstForwardedIP(t *testing.T) {
	for _, tc := range []struct{ name, trusted, want string }{
		{"default ignores forwarded headers", "", "127.0.0.1"},
		{"explicit trust all records first IP", "*", "198.51.100.9"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, err := New(platform.Config{DataDir: t.TempDir(), OperatorUsername: "owner", OperatorPassword: "a-secure-password-123", PublicOrigin: "http://127.0.0.1:8081", TrustedProxies: tc.trusted})
			if err != nil {
				t.Fatal(err)
			}
			// Supply the same forwarded chain to both configurations while using
			// the real login, asset operation, event write and event list handlers.
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				r.Header.Set("X-Forwarded-For", "198.51.100.9, 192.0.2.2")
				a.Handler.ServeHTTP(w, r)
			}))
			t.Cleanup(func() { s.Close(); a.Close() })
			c := &coreClient{t: t, app: a, server: s}
			c.login("a-secure-password-123")
			c.request("POST", "/api/v1/groups", map[string]any{"name": "Forwarded IP fixture"}, 201)
			rows := data(c.request("GET", "/api/v1/events", nil, 200))["list"].([]any)
			if len(rows) < 2 {
				t.Fatal("missing login or group operation event", rows)
			}
			for _, value := range rows {
				row := value.(map[string]any)
				if row["source"] != "request" || row["client_ip"] != tc.want {
					t.Fatalf("recorded source=%v IP=%v, want request %s", row["source"], row["client_ip"], tc.want)
				}
			}
		})
	}
}
