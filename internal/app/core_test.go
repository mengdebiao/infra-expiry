package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/mengdebiao/infra-expiry/internal/assets"
	"github.com/mengdebiao/infra-expiry/internal/platform"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type coreClient struct {
	t            *testing.T
	app          *Application
	server       *httptest.Server
	cookie, csrf string
}

func setup(t *testing.T) *coreClient {
	t.Helper()
	a, e := New(platform.Config{DataDir: t.TempDir(), OperatorUsername: "owner", OperatorPassword: "a-secure-password-123", PublicOrigin: "http://127.0.0.1:8081"})
	if e != nil {
		t.Fatal(e)
	}
	s := httptest.NewServer(a.Handler)
	t.Cleanup(func() { s.Close(); a.Close() })
	return &coreClient{t: t, app: a, server: s}
}
func (c *coreClient) request(method, path string, body any, want int) map[string]any {
	c.t.Helper()
	var b io.Reader
	if body != nil {
		x, e := json.Marshal(body)
		if e != nil {
			c.t.Fatal(e)
		}
		b = bytes.NewReader(x)
	}
	r, e := http.NewRequest(method, c.server.URL+path, b)
	if e != nil {
		c.t.Fatal(e)
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", "http://127.0.0.1:8081")
	if c.cookie != "" {
		r.Header.Set("Cookie", c.cookie)
	}
	if c.csrf != "" {
		r.Header.Set("X-CSRF-Token", c.csrf)
	}
	res, e := http.DefaultClient.Do(r)
	if e != nil {
		c.t.Fatal(e)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		c.t.Fatalf("%s %s status %d want %d: %s", method, path, res.StatusCode, want, raw)
	}
	var v map[string]any
	json.Unmarshal(raw, &v)
	if cookie := res.Header.Get("Set-Cookie"); cookie != "" {
		c.cookie = cookie
	}
	return v
}
func (c *coreClient) login(password string) {
	c.t.Helper()
	v := c.request("POST", "/api/v1/auth/login", map[string]any{"username": "owner", "password": password}, 200)
	data := v["data"].(map[string]any)
	c.csrf = data["csrf_token"].(string)
	u := data["user"].(map[string]any)
	if len(u) != 1 || u["username"] != "owner" {
		c.t.Fatalf("unexpected operator principal: %v", u)
	}
}
func data(v map[string]any) map[string]any { return v["data"].(map[string]any) }
func id(v map[string]any) int64            { return int64(data(v)["id"].(float64)) }
func path(resource string, n int64) string { return fmt.Sprintf("/api/v1/%s/%d", resource, n) }
func TestSingleIdentityAuthAndRevocation(t *testing.T) {
	c := setup(t)
	c.request("GET", "/api/v1/domains", nil, 401)
	c.request("POST", "/api/v1/auth/register", map[string]any{}, 404)
	c.request("GET", "/api/v1/users", nil, 404)
	c.request("GET", "/api/v1/memberships", nil, 404)
	c.login("a-secure-password-123")
	c.request("GET", "/api/v1/auth/me", nil, 200)
	saved := c.csrf
	c.csrf = ""
	c.request("POST", "/api/v1/groups", map[string]any{"name": "Blocked"}, 403)
	c.csrf = saved
	c.request("POST", "/api/v1/groups", map[string]any{"name": "Allowed", "owner_id": 1}, 422)
	second := &coreClient{t: t, app: c.app, server: c.server}
	second.login("a-secure-password-123")
	c.request("POST", "/api/v1/auth/password", map[string]any{"current_password": "a-secure-password-123", "new_password": "replacement-password-456"}, 200)
	second.request("GET", "/api/v1/auth/me", nil, 401)
	c.request("POST", "/api/v1/auth/login", map[string]any{"username": "owner", "password": "a-secure-password-123"}, 401)
	c.login("replacement-password-456")
	c.request("POST", "/api/v1/auth/logout", map[string]any{}, 200)
	c.request("GET", "/api/v1/auth/me", nil, 401)
}
func TestDomainDatesGroupsAndBatchRollback(t *testing.T) {
	c := setup(t)
	c.login("a-secure-password-123")
	gid := id(c.request("POST", "/api/v1/groups", map[string]any{"name": "Primary", "notes": "own"}, 201))
	d := c.request("POST", "/api/v1/domains", map[string]any{"name": "https://WWW.Example.COM/path", "group_id": gid, "expires_on": "2000-01-01T15:59:59.000000000Z", "reminder_enabled": false}, 201)
	n := id(d)
	if data(d)["name"] != "example.com" || data(d)["status"] != "expired" {
		t.Fatalf("normalized expired result: %v", d)
	}
	c.request("POST", "/api/v1/domains", map[string]any{"name": "example.com"}, 409)
	unknown := c.request("POST", "/api/v1/domains", map[string]any{"name": "unknown.example.org"}, 201)
	if data(unknown)["status"] != "unknown" || data(unknown)["effective_expires_on"] != nil {
		t.Fatalf("unknown date: %v", unknown)
	}
	_, e := c.app.DB.Exec("UPDATE domains SET detected_expires_on='2099-01-01T15:59:59.000000000Z' WHERE id=?", n)
	if e != nil {
		t.Fatal(e)
	}
	manual := data(c.request("GET", path("domains", n), nil, 200))
	if manual["effective_expires_on"] != "2000-01-01T15:59:59.000000000Z" {
		t.Fatal(manual)
	}
	auto := data(c.request("PATCH", path("domains", n), map[string]any{"expires_on": "2099-01-01T15:59:59.000000000Z"}, 200))
	if auto["effective_expires_on"] != "2099-01-01T15:59:59.000000000Z" || auto["expires_on"] != "2099-01-01T15:59:59.000000000Z" {
		t.Fatal(auto)
	}
	c.request("POST", "/api/v1/domains/batch-update", map[string]any{"ids": []int64{n, 99999}, "reminder_enabled": true}, 404)
	after := data(c.request("GET", path("domains", n), nil, 200))
	if after["reminder_enabled"] != false {
		t.Fatal("partial batch committed")
	}
	c.request("POST", "/api/v1/domains/batch-delete", map[string]any{"ids": []int64{n, 99999}}, 404)
	c.request("GET", path("domains", n), nil, 200)
	c.request("DELETE", path("groups", gid), nil, 200)
	if data(c.request("GET", path("domains", n), nil, 200))["group_id"] != nil {
		t.Fatal("group deletion did not unlink")
	}
	c.request("POST", "/api/v1/domains/batch-delete", map[string]any{"ids": []int64{n}}, 200)
	c.request("GET", path("domains", n), nil, 404)
}
func TestSQLFilteringPaginationPreferencesDashboard(t *testing.T) {
	c := setup(t)
	c.login("a-secure-password-123")
	for _, row := range []map[string]any{{"name": "a.com", "expires_on": "2000-01-01T15:59:59.000000000Z", "reminder_enabled": false}, {"name": "b.org"}, {"name": "c.net", "expires_on": "2099-01-01T15:59:59.000000000Z"}} {
		c.request("POST", "/api/v1/domains", row, 201)
	}
	v := data(c.request("GET", "/api/v1/domains?status=expired&page=1&size=1", nil, 200))
	if v["total"] != float64(1) || len(v["list"].([]any)) != 1 {
		t.Fatal(v)
	}
	v = data(c.request("GET", "/api/v1/domains?keyword=.com", nil, 200))
	if v["total"] != float64(1) {
		t.Fatal(v)
	}
	c.request("GET", "/api/v1/domains?size=101", nil, 422)
	c.request("GET", "/api/v1/domains?legacy=true", nil, 422)
	p := data(c.request("PATCH", "/api/v1/settings/preferences", map[string]any{"default_remind_days": 45, "check_interval_hours": 12, "reminder_time": "13:45"}, 200))
	if p["timezone"] != "Asia/Shanghai" {
		t.Fatal(p)
	}
	v = data(c.request("GET", "/api/v1/domains?keyword=.com", nil, 200))
	if v["list"].([]any)[0].(map[string]any)["effective_remind_days"] != float64(45) {
		t.Fatal(v)
	}
	dash := data(c.request("GET", "/api/v1/dashboard", nil, 200))
	counts := dash["domains"].(map[string]any)
	if counts["total"] != float64(3) || counts["expired"] != float64(1) || counts["unknown"] != float64(1) || counts["normal"] != float64(1) {
		t.Fatal(dash)
	}
	if dash["checks_failed"] != float64(0) || dash["notifications_failed"] != float64(0) {
		t.Fatal(dash)
	}
	events := data(c.request("GET", "/api/v1/events?category=asset", nil, 200))
	if events["total"].(float64) < 3 {
		t.Fatal(events)
	}
}
func TestSSLAndExactServerRenewal(t *testing.T) {
	c := setup(t)
	c.login("a-secure-password-123")
	ssl := c.request("POST", "/api/v1/ssl-monitors", map[string]any{"host": "https://Mail.Example.COM:465", "protocol": "smtp_starttls", "port": 587}, 201)
	if data(ssl)["host"] != "mail.example.com" || data(ssl)["port"] != float64(587) {
		t.Fatal(ssl)
	}
	sid := id(ssl)
	c.request("PATCH", path("ssl-monitors", sid), map[string]any{"expiry_mode": "manual", "not_after": "2000-01-01T00:00:00Z", "reminder_enabled": false}, 200)
	if data(c.request("GET", path("ssl-monitors", sid), nil, 200))["status"] != "expired" {
		t.Fatal("disabled reminder hid expiry")
	}
	s := c.request("POST", "/api/v1/servers", map[string]any{"name": "VM", "provider": "test", "expires_on": "2030-01-01T15:59:59.000000000Z", "renewal_price": "0.10", "currency": "USD", "configuration": map[string]any{"cpu_count": 2, "cpu_kind": "vcpu", "disks": []any{map[string]any{"size": "128", "unit": "GiB", "type": "ssd"}}}}, 201)
	n := id(s)
	c.request("POST", path("servers", n)+"/renewals", map[string]any{"expires_on": "2030-01-01T15:59:59.000000000Z", "price": "0.20", "currency": "USD"}, 422)
	c.request("POST", path("servers", n)+"/renewals", map[string]any{"request_key": "66666666-6666-4666-8666-666666666666", "mode": "record", "renewed_on": "2026-01-01", "expires_on": "2031-01-01T15:59:59.000000000Z", "price": "12345678901234567890.01", "currency": "USD"}, 201)
	v := data(c.request("GET", path("servers", n)+"/renewals", nil, 200))
	items := v["list"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["price"] != "12345678901234567890.01" {
		t.Fatal(v)
	}
	if data(c.request("GET", path("servers", n), nil, 200))["expires_on"] != "2031-01-01T15:59:59.000000000Z" {
		t.Fatal("renewal not applied")
	}
	c.request("PATCH", path("servers", n), map[string]any{"specification": "legacy"}, 422)
	v = data(c.request("GET", "/api/v1/servers?provider=test&region=missing", nil, 200))
	if v["total"] != float64(0) {
		t.Fatal(v)
	}
}
func TestDatesBusinessTimezoneDueTodayAndAtomicEvent(t *testing.T) {
	c := setup(t)
	c.login("a-secure-password-123")
	loc, _ := time.LoadLocation("Asia/Shanghai")
	at := time.Now().In(loc)
	today := time.Date(at.Year(), at.Month(), at.Day(), 23, 59, 59, 0, loc).UTC().Format("2006-01-02T15:04:05.000000000Z")
	v := c.request("POST", "/api/v1/domains", map[string]any{"name": "today.cn", "expires_on": today, "reminder_enabled": false}, 201)
	if data(v)["status"] != "due_today" || data(v)["remaining_days"] != float64(0) {
		t.Fatal(v)
	}
	before := data(c.request("GET", "/api/v1/events", nil, 200))["total"]
	c.request("POST", "/api/v1/domains/batch-update", map[string]any{"ids": []int64{id(v), 99999}, "group_id": nil}, 404)
	after := data(c.request("GET", "/api/v1/events", nil, 200))["total"]
	if before != after {
		t.Fatal("rollback left an event")
	}
	past := time.Now().Add(-31 * 24 * time.Hour).UTC().Format(time.RFC3339Nano)
	_, e := c.app.DB.Exec("INSERT INTO events(category,action,resource_type,message,outcome,created_at) VALUES('test','old','instance','retained','succeeded',?)", past)
	if e != nil {
		t.Fatal(e)
	}
	if e = assets.PruneEvents(context.Background(), c.app.DB, time.Now()); e != nil {
		t.Fatal(e)
	}
	var n int
	c.app.DB.QueryRow("SELECT count(*) FROM events WHERE category='test'").Scan(&n)
	if n != 0 {
		t.Fatal("old event survived retention")
	}
}
func TestConfigurationUnknownNumbersAndServerIPValidation(t *testing.T) {
	c := setup(t)
	c.login("a-secure-password-123")
	c.request("POST", "/api/v1/servers", map[string]any{"name": "bad IP", "ip": "not-an-ip"}, 422)
	v := c.request("POST", "/api/v1/servers", map[string]any{"name": "unknown", "ip": "2001:db8::1", "configuration": map[string]any{"cpu_count": nil, "memory_size": nil, "disks": []any{map[string]any{"size": nil, "type": "unknown", "unit": "GiB"}}}}, 201)
	cfg := data(v)["configuration"].(map[string]any)
	if cfg["memory_size"] != nil || cfg["cpu_count"] != nil {
		t.Fatal(cfg)
	}
	c.request("PATCH", path("servers", id(v)), map[string]any{"configuration": map[string]any{"unknown": 1}}, 422)
	c.request("POST", "/api/v1/domains/batch-delete", map[string]any{"ids": []int64{id(v), id(v)}}, 422)
}
func TestSSLPreciseInstantExpiryAndSQLStatus(t *testing.T) {
	c := setup(t)
	c.login("a-secure-password-123")
	at := time.Now().UTC()
	past := at.Add(-time.Minute).Format(time.RFC3339Nano)
	future := at.Add(time.Minute).Format(time.RFC3339Nano)
	v := c.request("POST", "/api/v1/ssl-monitors", map[string]any{"host": "expired.example.com", "expiry_mode": "manual", "not_after": past, "reminder_enabled": false}, 201)
	if data(v)["status"] != "expired" {
		t.Fatal(v)
	}
	current := c.request("POST", "/api/v1/ssl-monitors", map[string]any{"host": "future.example.com", "expiry_mode": "manual", "not_after": future}, 201)
	if data(current)["status"] != "due_today" && data(current)["status"] != "expiring" {
		t.Fatal(current)
	}
	filtered := data(c.request("GET", "/api/v1/ssl-monitors?status=expired", nil, 200))
	if filtered["total"] != float64(1) || filtered["list"].([]any)[0].(map[string]any)["id"] != data(v)["id"] {
		t.Fatal(filtered)
	}
	c.request("PATCH", path("ssl-monitors", id(v)), map[string]any{"not_after": "2030-01-01"}, 422)
	normalized := data(c.request("PATCH", path("ssl-monitors", id(v)), map[string]any{"not_after": "2030-01-01T12:00:00+08:00"}, 200))
	if normalized["effective_not_after"] != "2030-01-01T04:00:00Z" {
		t.Fatal(normalized)
	}
	_, e := c.app.DB.Exec("UPDATE ssl_monitors SET detected_not_after=? WHERE id=?", past, id(current))
	if e != nil {
		t.Fatal(e)
	}
	automatic := data(c.request("PATCH", path("ssl-monitors", id(current)), map[string]any{"expiry_mode": "automatic"}, 200))
	if automatic["status"] != "expired" || automatic["not_after"] != future {
		t.Fatal(automatic)
	}
}
