package automation

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"github.com/mengdebiao/infra-expiry/internal/outbound"
	"github.com/mengdebiao/infra-expiry/internal/platform"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

type resolver struct{}

func (resolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr("8.8.8.8")}, nil
}
func isolatedClient(t *testing.T, url string) *outbound.Client {
	t.Helper()
	address := strings.TrimPrefix(url, "http://")
	c, e := outbound.NewWithDependencies(outbound.Policy{}, outbound.Dependencies{Resolver: resolver{}, DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(c.CloseIdleConnections)
	return c
}
func TestBarkUsesPOSTAndChecksAPIResult(t *testing.T) {
	code, status := 400, 200
	var request map[string]string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/push" {
			t.Errorf("request=%s %s", r.Method, r.URL.Path)
		}
		json.NewDecoder(r.Body).Decode(&request)
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(map[string]int{"code": code})
	}))
	defer server.Close()
	d, e := newDetector(platform.Config{})
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	d.client = isolatedClient(t, server.URL)
	if e = d.sendBark(context.Background(), "http://bark.example", "private-key", "title", "body"); e == nil {
		t.Fatal("HTTP200/API400 incorrectly succeeded")
	}
	if request["device_key"] != "private-key" {
		t.Fatal("key missing from POST")
	}
	if request["group"] != "到期台账" || request["title"] != "title" || request["body"] != "body" {
		t.Fatal("Bark POST has incorrect grouping or message content")
	}
	code = 200
	status = 500
	if e = d.sendBark(context.Background(), "http://bark.example", "private-key", "title", "body"); e == nil {
		t.Fatal("HTTP500/API200 incorrectly succeeded")
	}
	status = 200
	if e = d.sendBark(context.Background(), "http://bark.example", "private-key", "title", "body"); e != nil {
		t.Fatal(e)
	}
}
func TestTLSAndSMTPVerifyCertificate(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()
	cert := server.Certificate()
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	endpoint := strings.TrimPrefix(server.URL, "https://")
	d, e := newDetector(platform.Config{})
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	d.roots = roots
	d.dial = func(ctx context.Context, network, address string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, endpoint)
	}
	r, e := d.SSL(context.Background(), "https://example.com/path", 443, "tls")
	if e != nil || r.NotAfter != cert.NotAfter.UTC().Format(time.RFC3339Nano) {
		t.Fatalf("TLS %+v %v", r, e)
	}
	if _, e = d.SSL(context.Background(), "wrong.example", 443, "tls"); e == nil {
		t.Fatal("hostname mismatch accepted")
	}
	listener, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer listener.Close()
	done := make(chan error, 1)
	go func() {
		conn, e := listener.Accept()
		if e != nil {
			done <- e
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(5 * time.Second))
		io.WriteString(conn, "220 smtp.example ESMTP\r\n")
		buf := make([]byte, 512)
		if _, e = conn.Read(buf); e != nil {
			done <- e
			return
		}
		io.WriteString(conn, "250-smtp.example\r\n250 STARTTLS\r\n")
		if _, e = conn.Read(buf); e != nil {
			done <- e
			return
		}
		io.WriteString(conn, "220 Ready for TLS\r\n")
		secure := tls.Server(conn, server.TLS)
		if e = secure.Handshake(); e != nil {
			done <- e
			return
		}
		if _, e = secure.Read(buf); e != nil {
			done <- e
			return
		}
		_, e = io.WriteString(secure, "250 smtp.example\r\n")
		done <- e
	}()
	d.dial = func(ctx context.Context, network, address string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, listener.Addr().String())
	}
	r, e = d.SSL(context.Background(), "example.com", 587, "smtp_starttls")
	if e != nil || r.Protocol != "smtp_starttls" {
		t.Fatalf("STARTTLS %+v %v", r, e)
	}
	if e = <-done; e != nil {
		t.Fatal(e)
	}
}
func TestFiniteRetryAndLeaseRecovery(t *testing.T) {
	db, cfg := fixture(t)
	id := addDomain(t, db, "automatic")
	calls := 0
	s, e := newService(db, cfg, dependencies{domain: func(context.Context, string) (DomainResult, error) {
		calls++
		return DomainResult{}, outbound.ErrTimeout
	}})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	jobs, e := s.EnqueueChecks(context.Background(), "domain.check", []int64{id})
	if e != nil {
		t.Fatal(e)
	}
	for n := 0; n < 3; n++ {
		db.Exec("UPDATE jobs SET available_ns=0 WHERE id=?", jobs[0].ID)
		if e = s.runOne(context.Background()); e != nil {
			t.Fatal(e)
		}
	}
	j, e := s.GetJob(context.Background(), jobs[0].ID)
	if e != nil || j.State != "failed" || j.Attempt != 3 || calls != 3 {
		t.Fatalf("finite retries=%+v calls=%d %v", j, calls, e)
	}
	s.ConfigureNotifications(context.Background(), map[string]any{"enabled": true, "bark_device_key": "isolated-key"})
	test, e := s.EnqueueTest(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	db.Exec("UPDATE jobs SET state='running',lease_token='old',lease_until_ns=0 WHERE id=?", test[0].ID)
	db.Exec("UPDATE notification_deliveries SET state='running' WHERE job_id=?", test[0].ID)
	if e = s.recover(context.Background(), true); e != nil {
		t.Fatal(e)
	}
	j, e = s.GetJob(context.Background(), test[0].ID)
	if e != nil || j.State != "failed" || j.ErrorCode == nil || *j.ErrorCode != "DELIVERY_UNCERTAIN" {
		t.Fatalf("uncertain send recovered=%+v %v", j, e)
	}
}
func TestNotificationDisabledAndChangedExpiryNeverSends(t *testing.T) {
	db, cfg := fixture(t)
	calls := 0
	s, e := newService(db, cfg, dependencies{send: func(context.Context, string, string, string, string) error { calls++; return nil }})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if _, e = s.EnqueueTest(context.Background()); e == nil {
		t.Fatal("unconfigured test accepted")
	}
	s.ConfigureNotifications(context.Background(), map[string]any{"enabled": true, "bark_device_key": "isolated-key"})
	if _, e = s.ConfigureNotifications(context.Background(), map[string]any{"bark_server": "https://api.day.app"}); e != nil {
		t.Fatal(e)
	}
	c, e := s.NotificationSettings(context.Background())
	if e != nil || !c.BarkKeyConfigured {
		t.Fatal("omitted key did not preserve")
	}
	jobs, e := s.EnqueueTest(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	s.ConfigureNotifications(context.Background(), map[string]any{"enabled": false})
	if e = s.runOne(context.Background()); e != nil {
		t.Fatal(e)
	}
	j, _ := s.GetJob(context.Background(), jobs[0].ID)
	if calls != 0 || j.State != "failed" {
		t.Fatal("disabled channel incorrectly sent")
	}
	s.ConfigureNotifications(context.Background(), map[string]any{"bark_device_key": ""})
	c, _ = s.NotificationSettings(context.Background())
	if c.BarkKeyConfigured {
		t.Fatal("empty key did not clear")
	}
}
