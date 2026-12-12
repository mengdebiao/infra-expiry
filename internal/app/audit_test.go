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
	for _, forwarded := range []string{"198.51.100.9, 192.0.2.2", "198.51.100.9, unknown"} {
		t.Run(forwarded, func(t *testing.T) {
			a, err := New(platform.Config{DataDir: t.TempDir(), OperatorUsername: "owner", OperatorPassword: "a-secure-password-123", PublicOrigin: "http://127.0.0.1:8081"})
			if err != nil {
				t.Fatal(err)
			}
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				r.Header.Set("X-Forwarded-For", forwarded)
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
				if row["source"] != "request" || row["client_ip"] != "198.51.100.9" {
					t.Fatalf("recorded source=%v IP=%v, want request 198.51.100.9", row["source"], row["client_ip"])
				}
			}
		})
	}
}
