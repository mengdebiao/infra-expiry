package app

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestAutomationProductionRegistryAndLifecycle(t *testing.T) {
	c := setup(t)
	c.login("a-secure-password-123")
	settings := data(c.request("GET", "/api/v1/settings/automation", nil, 200))
	if settings["running"] != true {
		t.Fatal("production workers not running")
	}
	c.request("GET", "/api/v1/settings/notifications", nil, 200)
	c.request("POST", "/api/v1/notifications/test", map[string]any{}, 409)
	ssl := c.request("POST", "/api/v1/ssl-monitors", map[string]any{"host": "127.0.0.1", "auto_check": false}, 201)
	n := id(ssl)
	queued := data(c.request("POST", fmt.Sprintf("/api/v1/ssl-monitors/%d/check", n), map[string]any{}, 200))
	jobs := queued["jobs"].([]any)
	jobID := int64(jobs[0].(map[string]any)["id"].(float64))
	deadline := time.Now().Add(5 * time.Second)
	for {
		j := data(c.request("GET", fmt.Sprintf("/api/v1/jobs/%d", jobID), nil, 200))
		if j["state"] == "failed" {
			if j["error_code"] != "TARGET_REJECTED" {
				t.Fatal(j)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("real executor did not process job")
		}
		time.Sleep(50 * time.Millisecond)
	}
	list := data(c.request("GET", "/api/v1/jobs?state=failed", nil, 200))
	if list["total"] != float64(1) {
		t.Fatal(list)
	}
	asset := data(c.request("GET", path("ssl-monitors", n), nil, 200))
	if asset["last_check_status"] != "failed" || asset["effective_not_after"] != nil {
		t.Fatal(asset)
	}
	// Process counters are observed after the committed job result and may lag
	// that database state briefly while the executor returns.
	for {
		diagnostics := data(c.request("GET", "/api/v1/system/diagnostics", nil, 200))["automation"].(map[string]any)
		outcomes, ok := diagnostics["outcomes"].(map[string]any)
		if ok && outcomes["failed"] == float64(1) && diagnostics["execution_attempts"].(float64) >= 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("failed job execution not observable", diagnostics)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if e := c.app.Close(); e != nil {
		t.Fatal(e)
	}
	res, e := http.Get(c.server.URL + "/health/ready")
	if e != nil {
		t.Fatal(e)
	}
	res.Body.Close()
	if res.StatusCode != 503 {
		t.Fatal("closed app reports ready")
	}
	if e = c.app.DB.PingContext(context.Background()); e == nil {
		t.Fatal("database not closed")
	}
}
func TestEmbeddedSPAAndMissingAPI(t *testing.T) {
	c := setup(t)
	res, e := http.Get(c.server.URL + "/servers")
	if e != nil {
		t.Fatal(e)
	}
	raw, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(string(raw), "/assets/") {
		t.Fatalf("real frontend not embedded: status=%d", res.StatusCode)
	}
	res, e = http.Get(c.server.URL + "/api/v1/missing")
	if e != nil {
		t.Fatal(e)
	}
	res.Body.Close()
	if res.StatusCode != 404 || !strings.Contains(res.Header.Get("Content-Type"), "json") {
		t.Fatal("API fallback served HTML")
	}
	res, e = http.Get(c.server.URL + "/assets/missing.js")
	if e != nil {
		t.Fatal(e)
	}
	res.Body.Close()
	if res.StatusCode != 404 {
		t.Fatal("missing asset served HTML")
	}
}
