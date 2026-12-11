package automation

import (
	"context"
	"database/sql"
	"github.com/mengdebiao/infra-expiry/internal/assets"
	"github.com/mengdebiao/infra-expiry/internal/outbound"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"
)

type reviewGateContext struct {
	context.Context
	reached, resume chan struct{}
}

func (c reviewGateContext) Deadline() (time.Time, bool) {
	close(c.reached)
	<-c.resume
	return time.Time{}, false
}

func TestReviewCancelBeforeActiveRegistration(t *testing.T) {
	db, cfg := fixture(t)
	var calls atomic.Int32
	s, e := newService(db, cfg, dependencies{send: func(context.Context, string, string, string, string) error { calls.Add(1); return nil }})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if _, e = s.ConfigureNotifications(context.Background(), map[string]any{"enabled": true, "bark_device_key": "isolated-review-fixture"}); e != nil {
		t.Fatal(e)
	}
	jobs, e := s.EnqueueTest(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	gate := reviewGateContext{Context: context.Background(), reached: make(chan struct{}), resume: make(chan struct{})}
	done := make(chan error, 1)
	go func() { done <- s.runOne(gate) }()
	select {
	case <-gate.reached:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not reach post-claim deadline boundary")
	}
	j, e := s.GetJob(context.Background(), jobs[0].ID)
	if e != nil || j.State != "running" {
		t.Fatalf("claim boundary %+v %v", j, e)
	}
	if e = s.Cancel(context.Background(), jobs[0].ID); e != nil {
		t.Fatal(e)
	}
	close(gate.resume)
	if e = <-done; e != nil {
		t.Fatal(e)
	}
	j, e = s.GetJob(context.Background(), jobs[0].ID)
	if e != nil {
		t.Fatal(e)
	}
	t.Logf("after cancel: job=%s error=%v sends=%d", j.State, j.ErrorCode, calls.Load())
	if calls.Load() != 0 {
		t.Fatalf("cancelled job dispatched %d Bark sends after cancellation committed", calls.Load())
	}
}

type reviewDeadlineConn struct{ net.Conn }

func (c reviewDeadlineConn) SetDeadline(time.Time) error {
	return c.Conn.SetDeadline(time.Now().Add(30 * time.Millisecond))
}
func TestReviewTLSHandshakeTimeoutRetries(t *testing.T) {
	db, cfg := fixture(t)
	loc, _ := time.LoadLocation("Asia/Shanghai")
	row, e := assets.New(db, loc).Save(context.Background(), "ssl_monitors", 0, map[string]any{"host": "example.com"})
	if e != nil {
		t.Fatal(e)
	}
	s, e := newService(db, cfg, dependencies{})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	s.detector.dial = func(context.Context, string, string) (net.Conn, error) {
		a, b := net.Pipe()
		go func() { defer b.Close(); io.Copy(io.Discard, b) }()
		return reviewDeadlineConn{a}, nil
	}
	s.dep.ssl = s.detector.SSL
	jobs, e := s.EnqueueChecks(context.Background(), "ssl.check", []int64{row["id"].(int64)})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.runOne(context.Background()); e != nil {
		t.Fatal(e)
	}
	j, e := s.GetJob(context.Background(), jobs[0].ID)
	if e != nil {
		t.Fatal(e)
	}
	code := ""
	if j.ErrorCode != nil {
		code = *j.ErrorCode
	}
	t.Logf("real TLS timeout state=%s attempt=%d code=%s", j.State, j.Attempt, code)
	if j.State != "pending" || code != "NETWORK_TIMEOUT" {
		t.Fatalf("transient TLS timeout did not enter retry: %+v code=%s", j, code)
	}
}

func TestReviewRDAPBodyTimeoutRetries(t *testing.T) {
	db, cfg := fixture(t)
	id := addDomain(t, db, "automatic")
	s, e := newService(db, cfg, dependencies{})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rdap+json")
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	client := server.Client()
	client.Timeout = 50 * time.Millisecond
	s.detector.bootstrap = map[string]string{"com": server.URL + "/"}
	s.detector.bootstrapAt = time.Now()
	s.detector.do = client.Do
	s.dep.domain = s.detector.Domain
	jobs, e := s.EnqueueChecks(context.Background(), "domain.check", []int64{id})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.runOne(context.Background()); e != nil {
		t.Fatal(e)
	}
	j, e := s.GetJob(context.Background(), jobs[0].ID)
	if e != nil {
		t.Fatal(e)
	}
	code := ""
	if j.ErrorCode != nil {
		code = *j.ErrorCode
	}
	t.Logf("real RDAP body timeout state=%s attempt=%d code=%s", j.State, j.Attempt, code)
	if j.State != "pending" || code != "NETWORK_TIMEOUT" {
		t.Fatalf("transient RDAP body timeout did not enter retry: %+v code=%s", j, code)
	}
}

func TestReviewBarkBodyTimeoutIsUncertain(t *testing.T) {
	db, cfg := fixture(t)
	s, e := newService(db, cfg, dependencies{})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	var accepted atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		accepted.Add(1)
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	client, e := outbound.NewWithDependencies(outbound.Policy{RequestTimeout: 50 * time.Millisecond}, outbound.Dependencies{Resolver: resolver{}, DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}})
	if e != nil {
		t.Fatal(e)
	}
	defer client.CloseIdleConnections()
	s.detector.client = client
	s.dep.send = s.detector.sendBark
	if _, e = s.ConfigureNotifications(context.Background(), map[string]any{"enabled": true, "bark_server": "http://bark.example", "bark_device_key": "isolated-review-fixture"}); e != nil {
		t.Fatal(e)
	}
	jobs, e := s.EnqueueTest(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	if e = s.runOne(context.Background()); e != nil {
		t.Fatal(e)
	}
	j, e := s.GetJob(context.Background(), jobs[0].ID)
	if e != nil {
		t.Fatal(e)
	}
	code := ""
	if j.ErrorCode != nil {
		code = *j.ErrorCode
	}
	t.Logf("Bark accepted=%d state=%s code=%s", accepted.Load(), j.State, code)
	if code != "DELIVERY_UNCERTAIN" {
		t.Fatalf("Bark body timeout was recorded as definite failure: %s", code)
	}
}

func TestReviewVerifiedTargetChangeDiscardsLateApply(t *testing.T) {
	db, cfg := fixture(t)
	id := addDomain(t, db, "automatic")
	loc, _ := time.LoadLocation("Asia/Shanghai")
	s, e := newService(db, cfg, dependencies{domain: func(context.Context, string) (DomainResult, error) {
		_, e := assets.New(db, loc).Save(context.Background(), "domains", id, map[string]any{"notes": "edited during network check"})
		date := "2031-01-01T15:59:59.000000000Z"
		return DomainResult{ExpiresOn: &date}, e
	}})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	jobs, e := s.EnqueueChecks(context.Background(), "domain.check", []int64{id})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.runOne(context.Background()); e != nil {
		t.Fatal(e)
	}
	var date sql.NullString
	if e = db.QueryRow("SELECT detected_expires_on FROM domains WHERE id=?", id).Scan(&date); e != nil {
		t.Fatal(e)
	}
	j, e := s.GetJob(context.Background(), jobs[0].ID)
	if e != nil {
		t.Fatal(e)
	}
	if date.Valid || j.State != "cancelled" || j.ErrorCode == nil || *j.ErrorCode != "TARGET_CHANGED" {
		t.Fatalf("late target-version apply date=%+v job=%+v", date, j)
	}
}
func TestReviewVerifiedLeaseAndApplyAtomicity(t *testing.T) {
	db, cfg := fixture(t)
	id := addDomain(t, db, "automatic")
	s, e := newService(db, cfg, dependencies{})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	jobs, e := s.EnqueueChecks(context.Background(), "domain.check", []int64{id})
	if e != nil {
		t.Fatal(e)
	}
	j, e := s.claim(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	date := "2031-01-01T15:59:59.000000000Z"
	if _, e = db.Exec("CREATE TRIGGER review_reject_event BEFORE INSERT ON events BEGIN SELECT RAISE(ABORT,'review fixture'); END"); e != nil {
		t.Fatal(e)
	}
	if e = s.finish(j, DomainResult{ExpiresOn: &date}, SSLResult{}, nil, false); e == nil {
		t.Fatal("event failure did not abort finish")
	}
	var observed sql.NullString
	var state string
	if e = db.QueryRow("SELECT detected_expires_on FROM domains WHERE id=?", id).Scan(&observed); e != nil {
		t.Fatal(e)
	}
	if e = db.QueryRow("SELECT state FROM jobs WHERE id=?", jobs[0].ID).Scan(&state); e != nil {
		t.Fatal(e)
	}
	if observed.Valid || state != "running" {
		t.Fatalf("non-atomic Apply date=%+v state=%s", observed, state)
	}
	if _, e = db.Exec("DROP TRIGGER review_reject_event"); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("UPDATE jobs SET lease_until_ns=0 WHERE id=?", j.ID); e != nil {
		t.Fatal(e)
	}
	if e = s.finish(j, DomainResult{ExpiresOn: &date}, SSLResult{}, nil, false); e != nil {
		t.Fatal(e)
	}
	if e = db.QueryRow("SELECT detected_expires_on FROM domains WHERE id=?", id).Scan(&observed); e != nil {
		t.Fatal(e)
	}
	if observed.Valid {
		t.Fatal("expired lease published late result")
	}
	if e = s.recover(context.Background(), false); e != nil {
		t.Fatal(e)
	}
	recovered, e := s.GetJob(context.Background(), j.ID)
	if e != nil || recovered.State != "pending" {
		t.Fatalf("lease recovery=%+v %v", recovered, e)
	}
}
func TestReviewVerifiedRenewalAndPagination(t *testing.T) {
	db, cfg := fixture(t)
	loc, _ := time.LoadLocation("Asia/Shanghai")
	asset := assets.New(db, loc)
	ctx := context.Background()
	before := testExpiryDay(time.Now().In(loc).AddDate(0, 0, 2))
	after := testExpiryDay(time.Now().In(loc).AddDate(0, 0, 5))
	row, e := asset.Save(ctx, "servers", 0, map[string]any{"name": "review-server", "expires_on": before})
	if e != nil {
		t.Fatal(e)
	}
	var sends atomic.Int32
	s, e := newService(db, cfg, dependencies{send: func(context.Context, string, string, string, string) error { sends.Add(1); return nil }})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if _, e = s.ConfigureNotifications(ctx, map[string]any{"enabled": true, "bark_device_key": "isolated-review-fixture"}); e != nil {
		t.Fatal(e)
	}
	if e = s.queueReminders(ctx, time.Now()); e != nil {
		t.Fatal(e)
	}
	if _, e = asset.CreateRenewal(ctx, "servers", row["id"].(int64), map[string]any{"request_key": "22222222-2222-4222-8222-222222222222", "mode": "record", "renewed_on": "2026-01-01", "expires_on": after, "price": "1.23", "currency": "CNY"}); e != nil {
		t.Fatal(e)
	}
	if e = s.queueReminders(ctx, time.Now()); e != nil {
		t.Fatal(e)
	}
	if e = s.runOne(ctx); e != nil {
		t.Fatal(e)
	}
	if e = s.runOne(ctx); e != nil {
		t.Fatal(e)
	}
	if e = s.queueReminders(ctx, time.Now()); e != nil {
		t.Fatal(e)
	}
	var deliveries int
	if e = db.QueryRow("SELECT count(*) FROM notification_deliveries").Scan(&deliveries); e != nil {
		t.Fatal(e)
	}
	if sends.Load() != 1 || deliveries != 2 {
		t.Fatalf("renewal/dedupe sends=%d deliveries=%d", sends.Load(), deliveries)
	}
	p, e := s.list(ctx, "jobs", url.Values{"page": {"2"}, "size": {"1"}, "sort": {"id"}, "order": {"ASC"}})
	if e != nil {
		t.Fatal(e)
	}
	if p["total"].(int) != 2 || len(p["list"].([]any)) != 1 {
		t.Fatalf("SQL page=%+v", p)
	}
	if _, e = s.list(ctx, "jobs", url.Values{"unknown": {"1"}}); e == nil {
		t.Fatal("unknown list query accepted")
	}
}
