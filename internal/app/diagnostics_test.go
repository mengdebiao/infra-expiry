package app

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRuntimeDiagnosticsRequireAuthAndUseRoutePatterns(t *testing.T) {
	c := setup(t)
	c.request("GET", "/api/v1/system/diagnostics", nil, 401)
	c.login("a-secure-password-123")
	c.request("GET", "/api/v1/domains/987654?keyword=private-domain.example", nil, 404)
	d := data(c.request("GET", "/api/v1/system/diagnostics", nil, 200))
	raw, _ := json.Marshal(d)
	for _, secret := range []string{"987654", "private-domain.example", "a-secure-password-123"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("diagnostics expose request data: %s", secret)
		}
	}
	db, ok := d["database"].(map[string]any)
	if !ok || db["max_open_connections"] != float64(4) {
		t.Fatal("missing database pool stats", d)
	}
	routes, ok := d["http"].([]any)
	if !ok {
		t.Fatal("missing HTTP measurements", d)
	}
	found := false
	for _, v := range routes {
		r := v.(map[string]any)
		if r["route"] == "/api/v1/domains/{id}" && r["client_errors"] == float64(1) && r["server_errors"] == float64(0) && r["requests"] == float64(1) {
			found = true
		}
	}
	if !found {
		t.Fatal("asset error was not recorded against its route template", routes)
	}
	a, ok := d["automation"].(map[string]any)
	if !ok || a["running"] != true || a["pending"] != float64(0) {
		t.Fatal("missing task diagnostics", d)
	}
}

func TestSystemStatusUsesAuthenticatedSharedModel(t *testing.T) {
	c := setup(t)
	c.request("GET", "/api/v1/system/status", nil, 401)
	c.login("a-secure-password-123")
	c.request("GET", "/api/v1/domains/987654", nil, 404)
	status := data(c.request("GET", "/api/v1/system/status", nil, 200))
	if status["state"] == "warning" {
		t.Fatal("4xx user request became a system warning", status)
	}
	if status["valid_for_seconds"] != float64(90) {
		t.Fatal("missing snapshot validity", status)
	}
	detail := data(c.request("GET", "/api/v1/system/diagnostics", nil, 200))["status"].(map[string]any)
	a, b := status["components"].([]any), detail["components"].([]any)
	if len(a) != 3 || len(b) != 3 {
		t.Fatal("status models differ", status, detail)
	}
	for i := range a {
		if a[i].(map[string]any)["code"] != b[i].(map[string]any)["code"] {
			t.Fatal("status rules differ", a, b)
		}
	}
	raw, _ := json.Marshal(status)
	for _, secret := range []string{"987654", "a-secure-password-123", "encrypted_key", "bark_server"} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("status leaked private data", secret)
		}
	}
}
