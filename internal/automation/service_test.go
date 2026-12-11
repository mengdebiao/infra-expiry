package automation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/mengdebiao/infra-expiry/internal/assets"
	"github.com/mengdebiao/infra-expiry/internal/platform"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T) (*sql.DB, platform.Config) {
	t.Helper()
	cfg := platform.Config{DataDir: t.TempDir(), PublicOrigin: "http://localhost:8081", BusinessTimezone: "Asia/Shanghai"}
	db, closeDB, e := platform.Open(context.Background(), cfg)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { closeDB() })
	return db, cfg
}
func addDomain(t *testing.T, db *sql.DB, mode string) int64 {
	t.Helper()
	loc, _ := time.LoadLocation("Asia/Shanghai")
	row, e := assets.New(db, loc).Save(context.Background(), "domains", 0, map[string]any{"name": "example.com", "expires_on": "2030-05-20T15:59:59.000000000Z"})
	if e != nil {
		t.Fatal(e)
	}
	return row["id"].(int64)
}

func TestRDAPQueriesAuthorityAndUnknownDates(t *testing.T) {
	var requests []string
	var authority string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/bootstrap" {
			json.NewEncoder(w).Encode(map[string]any{"services": []any{[]any{[]string{"com"}, []string{authority + "/"}}}})
			return
		}
		w.Write([]byte(`{"ldhName":"EXAMPLE.COM","events":[{"eventAction":"registration","eventDate":"2020-01-01T00:00:00Z"},{"eventAction":"expiration","eventDate":"2031-02-03T00:00:00Z"}]}`))
	}))
	defer server.Close()
	authority = server.URL
	d, e := newDetector(platform.Config{BusinessTimezone: "Asia/Shanghai"})
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	d.bootstrapURL = server.URL + "/bootstrap"
	d.do = server.Client().Do
	result, e := d.Domain(context.Background(), "https://EXAMPLE.com/a")
	if e != nil || result.ExpiresOn == nil || *result.ExpiresOn != "2031-02-03T00:00:00.000000000Z" {
		t.Fatalf("RDAP=%+v error=%v", result, e)
	}
	if len(requests) != 2 || requests[0] != "/bootstrap" || requests[1] != "/domain/example.com" {
		t.Fatalf("authoritative request=%v", requests)
	}
}

func TestJobDedupeManualExpiryAndFailureRetention(t *testing.T) {
	db, cfg := fixture(t)
	id := addDomain(t, db, "manual")
	fail := false
	s, e := newService(db, cfg, dependencies{domain: func(context.Context, string) (DomainResult, error) {
		if fail {
			return DomainResult{}, errors.New("private provider detail must not leak")
		}
		date := "2031-02-03T15:59:59.000000000Z"
		return DomainResult{ExpiresOn: &date}, nil
	}})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	ctx := context.Background()
	a, e := s.EnqueueChecks(ctx, "domain.check", []int64{id})
	if e != nil {
		t.Fatal(e)
	}
	b, e := s.EnqueueChecks(ctx, "domain.check", []int64{id})
	if e != nil || a[0].ID != b[0].ID {
		t.Fatal("pending resource dedupe failed")
	}
	if e = s.runOne(ctx); e != nil {
		t.Fatal(e)
	}
	var manual, detected, status string
	if e = db.QueryRow("SELECT expires_on,detected_expires_on,last_check_status FROM domains WHERE id=?", id).Scan(&manual, &detected, &status); e != nil || manual != "2031-02-03T15:59:59.000000000Z" || detected != "2031-02-03T15:59:59.000000000Z" || status != "succeeded" {
		t.Fatalf("manual/detected=%q/%q/%q err=%v", manual, detected, status, e)
	}
	fail = true
	if _, e = s.EnqueueChecks(ctx, "domain.check", []int64{id}); e != nil {
		t.Fatal(e)
	}
	if e = s.runOne(ctx); e != nil {
		t.Fatal(e)
	}
	db.QueryRow("SELECT detected_expires_on,last_check_status FROM domains WHERE id=?", id).Scan(&detected, &status)
	if detected != "2031-02-03T15:59:59.000000000Z" || status != "failed" {
		t.Fatalf("failure overwrote observation: %q %q", detected, status)
	}
	var errorCode string
	db.QueryRow("SELECT error_code FROM jobs ORDER BY id DESC LIMIT 1").Scan(&errorCode)
	if errorCode == "" || strings.Contains(errorCode, "private") {
		t.Fatalf("unsafe failure=%q", errorCode)
	}
}

func TestBatchRollbackAndCancelledLateResult(t *testing.T) {
	db, cfg := fixture(t)
	id := addDomain(t, db, "automatic")
	started, finish := make(chan struct{}), make(chan struct{})
	s, e := newService(db, cfg, dependencies{domain: func(context.Context, string) (DomainResult, error) {
		close(started)
		<-finish
		date := "2031-02-03T15:59:59.000000000Z"
		return DomainResult{ExpiresOn: &date}, nil
	}})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if _, e = s.EnqueueChecks(context.Background(), "domain.check", []int64{id, 99999}); e == nil {
		t.Fatal("missing target batch accepted")
	}
	var count int
	db.QueryRow("SELECT count(*) FROM jobs").Scan(&count)
	if count != 0 {
		t.Fatal("batch partially persisted")
	}
	jobs, e := s.EnqueueChecks(context.Background(), "domain.check", []int64{id})
	if e != nil {
		t.Fatal(e)
	}
	done := make(chan error, 1)
	go func() { done <- s.runOne(context.Background()) }()
	<-started
	if e = s.Cancel(context.Background(), jobs[0].ID); e != nil {
		t.Fatal(e)
	}
	close(finish)
	if e = <-done; e != nil {
		t.Fatal(e)
	}
	var date sql.NullString
	db.QueryRow("SELECT detected_expires_on FROM domains WHERE id=?", id).Scan(&date)
	if date.Valid {
		t.Fatal("cancelled late result published")
	}
	job, e := s.GetJob(context.Background(), jobs[0].ID)
	if e != nil || job.State != "cancelled" {
		t.Fatalf("cancelled=%+v %v", job, e)
	}
}

func TestBarkEncryptionResultAndDailyDedupe(t *testing.T) {
	db, cfg := fixture(t)
	loc, _ := time.LoadLocation("Asia/Shanghai")
	row, e := assets.New(db, loc).Save(context.Background(), "servers", 0, map[string]any{"name": "Soon server", "expires_on": testExpiryDay(time.Now().In(loc).AddDate(0, 0, 2))})
	if e != nil {
		t.Fatal(e)
	}
	_ = row
	calls := 0
	s, e := newService(db, cfg, dependencies{send: func(ctx context.Context, server, key, title, body string) error {
		calls++
		if key != "private-device-key" {
			t.Fatal("wrong device key")
		}
		return nil
	}})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if _, e = s.ConfigureNotifications(context.Background(), map[string]any{"enabled": true, "bark_server": "https://api.day.app", "bark_device_key": "private-device-key"}); e != nil {
		t.Fatal(e)
	}
	var cipher string
	db.QueryRow("SELECT encrypted_key FROM notification_config WHERE id=1").Scan(&cipher)
	if cipher == "" || strings.Contains(cipher, "private-device-key") {
		t.Fatal("secret not encrypted")
	}
	cfgPublic, e := s.NotificationSettings(context.Background())
	encoded, _ := json.Marshal(cfgPublic)
	if e != nil || strings.Contains(string(encoded), "private-device-key") {
		t.Fatal("secret leaked in public settings")
	}
	if e = s.queueReminders(context.Background(), time.Now()); e != nil {
		t.Fatal(e)
	}
	if e = s.queueReminders(context.Background(), time.Now()); e != nil {
		t.Fatal(e)
	}
	if e = s.runOne(context.Background()); e != nil {
		t.Fatal(e)
	}
	if calls != 1 {
		t.Fatalf("daily sends=%d", calls)
	}
	var id int64
	db.QueryRow("SELECT id FROM notification_deliveries LIMIT 1").Scan(&id)
	if _, e = s.RetryDelivery(context.Background(), id); e == nil {
		t.Fatal("successful notification retried")
	}
}

// Build current-format test inputs for a business calendar day.
func testExpiryDay(at time.Time) string {
	return time.Date(at.Year(), at.Month(), at.Day(), 23, 59, 59, 0, at.Location()).UTC().Format("2006-01-02T15:04:05.000000000Z")
}
