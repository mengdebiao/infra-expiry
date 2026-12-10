package outbound

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type resolverFunc func(context.Context, string, string) ([]netip.Addr, error)

func (f resolverFunc) LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error) {
	return f(ctx, network, host)
}

func TestDefaultPolicyRejectsLoopback(t *testing.T) {
	c, err := New(Policy{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseIdleConnections()
	_, err = c.DialContext(context.Background(), "tcp", "127.0.0.1:80")
	if err == nil {
		t.Fatal("loopback dial was accepted")
	}
}

func TestAddressPolicy(t *testing.T) {
	rejected := []string{
		"0.1.2.3", "10.0.0.1", "100.64.0.1", "100.100.100.200", "127.0.0.1", "169.254.169.254", "172.16.0.1", "192.0.0.1", "192.0.2.1", "192.88.99.1", "192.168.1.1", "198.18.0.1", "198.51.100.1", "203.0.113.1", "224.0.0.1", "240.0.0.1", "255.255.255.255",
		"::", "::1", "::ffff:127.0.0.1", "64:ff9b::a9fe:a9fe", "64:ff9b:1::1", "100::1", "100:0:0:1::1", "2001::1", "2001:db8::1", "2002::1", "3fff::1", "5f00::1", "fd00::1", "fe80::1", "ff00::1",
	}
	for _, raw := range rejected {
		t.Run(raw, func(t *testing.T) {
			var calls atomic.Int32
			c, err := NewWithDependencies(Policy{}, Dependencies{DialContext: func(context.Context, string, string) (net.Conn, error) {
				calls.Add(1)
				return nil, errors.New("dial must not happen")
			}})
			if err != nil {
				t.Fatal(err)
			}
			defer c.CloseIdleConnections()
			_, err = c.DialContext(context.Background(), "tcp", net.JoinHostPort(raw, "80"))
			if !errors.Is(err, ErrRejected) || calls.Load() != 0 {
				t.Fatalf("got %v; dials %d", err, calls.Load())
			}
		})
	}
	for _, raw := range []string{"93.184.216.34", "2606:4700:4700::1111", "::ffff:93.184.216.34"} {
		t.Run("public/"+raw, func(t *testing.T) {
			var got string
			c, err := NewWithDependencies(Policy{}, Dependencies{DialContext: func(_ context.Context, _ string, address string) (net.Conn, error) { got = address; return nil, io.EOF }})
			if err != nil {
				t.Fatal(err)
			}
			defer c.CloseIdleConnections()
			_, err = c.DialContext(context.Background(), "tcp", net.JoinHostPort(raw, "80"))
			want := net.JoinHostPort(netip.MustParseAddr(raw).Unmap().String(), "80")
			if got != want || errors.Is(err, ErrRejected) {
				t.Fatalf("dial %q want %q error %v", got, want, err)
			}
		})
	}
	for _, raw := range []string{"10.0.0.1", "172.16.0.1", "192.168.1.1", "fd00::1", "127.0.0.1", "169.254.169.254", "100.100.100.200", "64:ff9b::a9fe:a9fe"} {
		t.Run("private-option/"+raw, func(t *testing.T) {
			var calls atomic.Int32
			c, err := NewWithDependencies(Policy{AllowPrivateNetworks: true}, Dependencies{DialContext: func(context.Context, string, string) (net.Conn, error) { calls.Add(1); return nil, io.EOF }})
			if err != nil {
				t.Fatal(err)
			}
			defer c.CloseIdleConnections()
			_, err = c.DialContext(context.Background(), "tcp", net.JoinHostPort(raw, "80"))
			allowed := strings.HasPrefix(raw, "10.") || strings.HasPrefix(raw, "172.") || strings.HasPrefix(raw, "192.168.") || strings.HasPrefix(raw, "fd")
			if (calls.Load() == 1) != allowed || errors.Is(err, ErrRejected) == allowed {
				t.Fatalf("calls %d error %v", calls.Load(), err)
			}
		})
	}
}

func TestNormalizeURL(t *testing.T) {
	invalid := []string{"", "ftp://example.com", "http:///x", "http://u:p@example.com", "http://example.com/#", "http://example.com/#x", "http://[fe80::1%25en0]", "http://example.com:", "http://example.com:0", "http://example.com:65536", "http://example.com:no", "http://example.com/\x00", "http://example.com/\n", "http://example.com/%00", "http://example.com/?q=%0A", "http://[::1", "http://::1", "http://-bad.example", "http://a..example", "http://a_b.example", "http://" + strings.Repeat("a", 64) + ".example", "http://" + strings.Repeat("a.", 127) + "com", "http://example.com/" + strings.Repeat("x", 8192)}
	for _, raw := range invalid {
		t.Run(raw[:min(len(raw), 80)], func(t *testing.T) {
			if _, err := NormalizeURL(raw); !errors.Is(err, ErrRejected) {
				t.Fatalf("expected rejection, got %v", err)
			}
		})
	}
	for _, tt := range []struct{ raw, want string }{{"HTTPS://BÜCHER.Example:443/a?q=1&x=%2F", "https://xn--bcher-kva.example:443/a?q=1&x=%2F"}, {"http://[2606:4700:4700::1111]/", "http://[2606:4700:4700::1111]/"}, {"http://EXAMPLE.com./?q=kept", "http://example.com/?q=kept"}} {
		u, err := NormalizeURL(tt.raw)
		if err != nil || u.String() != tt.want {
			t.Fatalf("normalize got %v %v", u, err)
		}
	}
}

func TestPolicyDefaultsAndNegativeValues(t *testing.T) {
	c, err := New(Policy{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseIdleConnections()
	if c.policy.RequestTimeout != 10*time.Second || c.policy.DialTimeout != 5*time.Second || c.policy.MaxResponseBytes != 2<<20 || c.policy.MaxRedirects != 5 {
		t.Fatal("incorrect default policy")
	}
	tr := c.transport
	if tr.Proxy != nil || tr.MaxResponseHeaderBytes != 64<<10 || tr.MaxIdleConns != 16 || tr.MaxIdleConnsPerHost != 2 || tr.IdleConnTimeout != 30*time.Second {
		t.Fatal("incorrect transport bounds")
	}
	for _, p := range []Policy{{RequestTimeout: -1}, {DialTimeout: -1}, {MaxResponseBytes: -1}, {MaxRedirects: -1}} {
		if _, err := New(p); err == nil {
			t.Fatal("negative policy accepted")
		}
	}
}

func fixtureClient(t *testing.T, p Policy, srv *httptest.Server) *Client {
	t.Helper()
	c, err := NewWithDependencies(p, Dependencies{
		Resolver: resolverFunc(func(context.Context, string, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		}),
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, _, err := net.SplitHostPort(address)
			if err != nil || host != "93.184.216.34" {
				t.Errorf("unvalidated dial %q", address)
				return nil, io.EOF
			}
			return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.CloseIdleConnections)
	return c
}

func TestRealHTTPAndHostOverride(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "fixture.example" {
			t.Errorf("Host = %q", r.Host)
		}
		if r.URL.RawQuery != "kept=1" {
			t.Errorf("query = %q", r.URL.RawQuery)
		}
		io.WriteString(w, "actual response")
	}))
	defer srv.Close()
	c := fixtureClient(t, Policy{}, srv)
	req, _ := http.NewRequest("GET", "http://fixture.example/path?kept=1", nil)
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || string(body) != "actual response" {
		t.Fatalf("response %q error %v", body, err)
	}
	req.Host = "different.example"
	if _, err = c.Do(req); !errors.Is(err, ErrRejected) {
		t.Fatalf("override error %v", err)
	}
}

func TestDNSSetAllValidatedAndBounded(t *testing.T) {
	for _, addresses := range [][]netip.Addr{{netip.MustParseAddr("93.184.216.34"), netip.MustParseAddr("127.0.0.1")}, make([]netip.Addr, 65), {}} {
		var calls atomic.Int32
		c, err := NewWithDependencies(Policy{}, Dependencies{Resolver: resolverFunc(func(context.Context, string, string) ([]netip.Addr, error) { return addresses, nil }), DialContext: func(context.Context, string, string) (net.Conn, error) { calls.Add(1); return nil, io.EOF }})
		if err != nil {
			t.Fatal(err)
		}
		defer c.CloseIdleConnections()
		req, _ := http.NewRequest("GET", "http://fixture.example/fixture-secret-marker?q=fixture-secret-marker", nil)
		_, err = c.Do(req)
		if !errors.Is(err, ErrRejected) || calls.Load() != 0 {
			t.Fatalf("error %v dials %d", err, calls.Load())
		}
		assertSafeError(t, err, "fixture.example")
	}
}

func assertSafeError(t *testing.T, err error, host string) {
	t.Helper()
	if err == nil {
		t.Fatal("expected safe error")
	}
	for current := err; current != nil; current = errors.Unwrap(current) {
		if strings.Contains(current.Error(), "fixture-secret-marker") || strings.Contains(current.Error(), host) {
			t.Fatalf("unsafe public error: %v", current)
		}
		if multi, ok := current.(interface{ Unwrap() []error }); ok {
			for _, nested := range multi.Unwrap() {
				assertSafeError(t, nested, host)
			}
		}
	}
}

func TestCancellationAndTimeout(t *testing.T) {
	for _, cancel := range []bool{true, false} {
		t.Run(map[bool]string{true: "cancel", false: "timeout"}[cancel], func(t *testing.T) {
			reached := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(reached); <-r.Context().Done() }))
			defer srv.Close()
			c := fixtureClient(t, Policy{RequestTimeout: time.Second}, srv)
			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			req, _ := http.NewRequestWithContext(ctx, "GET", "http://fixture.example/fixture-secret-marker", nil)
			done := make(chan error, 1)
			go func() { _, err := c.Do(req); done <- err }()
			<-reached
			if cancel {
				stop()
			}
			err := <-done
			want := ErrTimeout
			if cancel {
				want = ErrCanceled
			}
			if !errors.Is(err, want) {
				t.Fatalf("got %v want %v", err, want)
			}
			assertSafeError(t, err, "fixture.example")
		})
	}
}

func TestRedirectMethodsAndBodies(t *testing.T) {
	for _, tt := range []struct {
		name, method, body string
		status             int
		noRedirect         bool
		follow             bool
	}{
		{"post307", "POST", "payload", 307, false, false}, {"post308", "POST", "payload", 308, false, false}, {"get-body", "GET", "payload", 302, false, false}, {"get-no-redirect", "GET", "", 302, true, false}, {"get-follow", "GET", "", 302, false, true}, {"head-follow", "HEAD", "", 302, false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var targetCalls atomic.Int32
			var sourceBody string
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				targetCalls.Add(1)
				io.WriteString(w, "redirect target content")
			}))
			defer target.Close()
			_, targetPort, _ := net.SplitHostPort(target.Listener.Addr().String())
			source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				sourceBody = string(b)
				w.Header().Set("Location", "http://second.example:"+targetPort+"/final")
				w.WriteHeader(tt.status)
			}))
			defer source.Close()
			c := routingClient(t, Policy{}, nil)
			var body io.Reader
			if tt.body != "" {
				body = strings.NewReader(tt.body)
			}
			req, _ := http.NewRequest(tt.method, fixtureURL(source, "fixture.example", "/start"), body)
			var resp *http.Response
			var err error
			if tt.noRedirect {
				resp, err = c.DoNoRedirect(req)
			} else {
				resp, err = c.Do(req)
			}
			if err != nil {
				t.Fatal(err)
			}
			b, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			if err != nil {
				t.Fatal(err)
			}
			if tt.follow {
				if targetCalls.Load() != 1 || resp.StatusCode != 200 || (tt.method == "GET" && string(b) != "redirect target content") {
					t.Fatalf("calls %d status %d body %q", targetCalls.Load(), resp.StatusCode, b)
				}
			} else if targetCalls.Load() != 0 || resp.StatusCode != tt.status {
				t.Fatalf("calls %d status %d", targetCalls.Load(), resp.StatusCode)
			}
			if sourceBody != tt.body {
				t.Fatalf("sent body %q want %q", sourceBody, tt.body)
			}
		})
	}
}

func fixtureURL(srv *httptest.Server, host, path string) string {
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	scheme := "http"
	if strings.HasPrefix(srv.URL, "https:") {
		scheme = "https"
	}
	return scheme + "://" + net.JoinHostPort(host, port) + path
}
func routingClient(t *testing.T, p Policy, roots *x509.CertPool) *Client {
	t.Helper()
	c, err := NewWithDependencies(p, Dependencies{RootCAs: roots, Resolver: resolverFunc(func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
	}), DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil || host != "93.184.216.34" {
			t.Errorf("unvalidated dial %q", address)
			return nil, io.EOF
		}
		return (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort("127.0.0.1", port))
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.CloseIdleConnections)
	return c
}

func tlsFixture(t *testing.T, handler http.Handler) *httptest.Server {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{"fixture.example", "sub.fixture.example", "second.example"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(handler)
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

func TestTLSRootAndHostnameSNI(t *testing.T) {
	srv := tlsFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS.ServerName != "fixture.example" {
			t.Errorf("SNI %q", r.TLS.ServerName)
		}
		io.WriteString(w, "verified tls content")
	}))
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	c := routingClient(t, Policy{}, roots)
	req, _ := http.NewRequest("GET", fixtureURL(srv, "fixture.example", "/"), nil)
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || string(b) != "verified tls content" {
		t.Fatalf("body %q error %v", b, err)
	}
	untrusted := routingClient(t, Policy{}, nil)
	req, _ = http.NewRequest("GET", fixtureURL(srv, "fixture.example", "/fixture-secret-marker?q=fixture-secret-marker"), nil)
	_, err = untrusted.Do(req)
	assertSafeError(t, err, "fixture.example")
}

func TestRedirectHeadersAcrossOrigins(t *testing.T) {
	for _, change := range []string{"same", "subdomain", "port", "downgrade", "other-host", "return-origin"} {
		t.Run(change, func(t *testing.T) {
			var received atomic.Int32
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Referer") != "" {
					t.Error("Referer leaked")
				}
				for _, name := range []string{"Authorization", "Cookie", "Proxy-Authorization"} {
					present := r.Header.Get(name) != ""
					if present != (change == "same") {
						t.Errorf("%s presence %v", name, present)
					}
				}
				received.Add(1)
				io.WriteString(w, "header checked content")
			})
			target := httptest.NewServer(handler)
			defer target.Close()
			source := httptest.NewServer(nil)
			defer source.Close()
			host := "fixture.example"
			if change == "subdomain" {
				host = "sub.fixture.example"
			}
			if change == "other-host" {
				host = "second.example"
			}
			dest := fixtureURL(target, host, "/final")
			if change == "same" {
				dest = fixtureURL(source, "fixture.example", "/final")
			}
			if change == "return-origin" {
				dest = fixtureURL(target, "second.example", "/back")
				target.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Header.Get("Authorization") != "" {
						t.Error("auth reached intermediate")
					}
					http.Redirect(w, r, fixtureURL(source, "fixture.example", "/final"), 302)
				})
			}
			source.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Referer") != "" {
					t.Error("initial Referer leaked")
				}
				if r.URL.Path == "/final" {
					handler.ServeHTTP(w, r)
					return
				}
				http.Redirect(w, r, dest, 302)
			})
			roots := (*x509.CertPool)(nil)
			if change == "downgrade" {
				source.Close()
				source = tlsFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, dest, 302) }))
				roots = x509.NewCertPool()
				roots.AddCert(source.Certificate())
			}
			c := routingClient(t, Policy{}, roots)
			req, _ := http.NewRequest("GET", fixtureURL(source, "fixture.example", "/start"), nil)
			req.Header = http.Header{"authorization": []string{"fixture-secret-marker"}, "cookie": []string{"session=fixture-secret-marker"}, "proxy-authorization": []string{"fixture-secret-marker"}, "referer": []string{"http://fixture.example/fixture-secret-marker"}}
			resp, err := c.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			b, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			if err != nil || string(b) != "header checked content" || received.Load() != 1 {
				t.Fatalf("body %q error %v received %d", b, err, received.Load())
			}
		})
	}
}

func TestRedirectValidationAndRebinding(t *testing.T) {
	for _, mode := range []string{"private", "rebind", "limit"} {
		t.Run(mode, func(t *testing.T) {
			var lookups, dials atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				location := "/again"
				if mode == "private" {
					location = "http://169.254.169.254/fixture-secret-marker"
				}
				http.Redirect(w, r, location, 302)
			}))
			defer srv.Close()
			c, err := NewWithDependencies(Policy{}, Dependencies{Resolver: resolverFunc(func(context.Context, string, string) ([]netip.Addr, error) {
				n := lookups.Add(1)
				if mode == "rebind" && n > 1 {
					return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
				}
				return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
			}), DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
				host, _, _ := net.SplitHostPort(address)
				if host != "93.184.216.34" {
					t.Errorf("private dial %q", address)
				}
				dials.Add(1)
				return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
			}})
			if err != nil {
				t.Fatal(err)
			}
			defer c.CloseIdleConnections()
			req, _ := http.NewRequest("GET", fixtureURL(srv, "fixture.example", "/fixture-secret-marker"), nil)
			_, err = c.Do(req)
			if !errors.Is(err, ErrRejected) {
				t.Fatalf("error %v", err)
			}
			assertSafeError(t, err, "fixture.example")
			if mode != "limit" && dials.Load() != 1 {
				t.Fatalf("dials %d", dials.Load())
			}
			if mode == "limit" && lookups.Load() != 6 {
				t.Fatalf("lookups %d expected initial+5", lookups.Load())
			}
		})
	}
}

func TestResponseLimitsAndSafeReadErrors(t *testing.T) {
	for _, tt := range []struct {
		name      string
		size      int
		unknown   bool
		wantLarge bool
	}{{"known-boundary", 2 << 20, false, false}, {"known-over", (2 << 20) + 1, false, true}, {"unknown-boundary", 2 << 20, true, false}, {"unknown-over", (2 << 20) + 1, true, true}} {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tt.unknown {
					w.(http.Flusher).Flush()
				} else {
					w.Header().Set("Content-Length", strconv.Itoa(tt.size))
				}
				io.Copy(w, io.LimitReader(zeroReader{}, int64(tt.size)))
			}))
			defer srv.Close()
			c := fixtureClient(t, Policy{}, srv)
			req, _ := http.NewRequest("GET", "http://fixture.example/fixture-secret-marker", nil)
			resp, err := c.Do(req)
			if err == nil {
				var b []byte
				b, err = io.ReadAll(resp.Body)
				resp.Body.Close()
				if !tt.wantLarge && len(b) != tt.size {
					t.Fatalf("length %d", len(b))
				}
			}
			if tt.wantLarge {
				if !errors.Is(err, ErrResponseTooLarge) {
					t.Fatalf("got %v", err)
				}
				assertSafeError(t, err, "fixture.example")
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, buf, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		buf.WriteString("HTTP/1.1 200 OK\r\nContent-Length: 100\r\n\r\nfixture-secret-marker")
		buf.Flush()
	}))
	defer srv.Close()
	c := fixtureClient(t, Policy{}, srv)
	req, _ := http.NewRequest("GET", "http://fixture.example/fixture-secret-marker?q=fixture-secret-marker", nil)
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.ReadAll(resp.Body)
	resp.Body.Close()
	assertSafeError(t, err, "fixture.example")
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func TestPublicDoSanitizesStandardLibraryErrors(t *testing.T) {
	for _, stage := range []string{"dns", "dial", "redirect"} {
		t.Run(stage, func(t *testing.T) {
			var srv *httptest.Server
			if stage == "redirect" {
				srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Location", "http://fixture.example/%fixture-secret-marker")
					w.WriteHeader(302)
				}))
				defer srv.Close()
			}
			c, err := NewWithDependencies(Policy{}, Dependencies{Resolver: resolverFunc(func(context.Context, string, string) ([]netip.Addr, error) {
				if stage == "dns" {
					return nil, errors.New("fixture.example fixture-secret-marker")
				}
				return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
			}), DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
				if stage == "dial" {
					return nil, &net.OpError{Op: "dial", Net: network, Err: errors.New("fixture.example fixture-secret-marker")}
				}
				return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
			}})
			if err != nil {
				t.Fatal(err)
			}
			defer c.CloseIdleConnections()
			req, _ := http.NewRequest("GET", "http://fixture.example/fixture-secret-marker?q=fixture-secret-marker", nil)
			_, err = c.Do(req)
			assertSafeError(t, err, "fixture.example")
		})
	}
}

func TestNoRedirectReturnsMalformedLocation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "http://fixture.example/%fixture-secret-marker")
		w.WriteHeader(302)
	}))
	defer srv.Close()
	c := fixtureClient(t, Policy{}, srv)
	req, _ := http.NewRequest("GET", "http://fixture.example/", nil)
	resp, err := c.DoNoRedirect(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 302 || !strings.Contains(resp.Header.Get("Location"), "fixture-secret-marker") {
		t.Fatal("original response not preserved")
	}
}

func TestDialRejectsNonAuthorityAndHostOverrideResidue(t *testing.T) {
	c, err := NewWithDependencies(Policy{}, Dependencies{DialContext: func(context.Context, string, string) (net.Conn, error) { return nil, io.EOF }})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseIdleConnections()
	for _, address := range []string{"93.184.216.34:80/path", "93.184.216.34:80?query=1", "93.184.216.34:80?"} {
		if _, err := c.DialContext(context.Background(), "tcp", address); !errors.Is(err, ErrRejected) {
			t.Errorf("non-authority accepted: %v", err)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "content") }))
	defer srv.Close()
	client := fixtureClient(t, Policy{}, srv)
	for _, override := range []string{"fixture.example/path", "fixture.example?query=1", "fixture.example?"} {
		req, _ := http.NewRequest("GET", "http://fixture.example/", nil)
		req.Host = override
		if _, err := client.Do(req); !errors.Is(err, ErrRejected) {
			t.Errorf("Host residue accepted: %v", err)
		}
	}
}

func TestPublicBodyTimeoutUsesSafeError(t *testing.T) {
	reached := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		io.WriteString(w, "fixture-secret-marker")
		w.(http.Flusher).Flush()
		close(reached)
		<-r.Context().Done()
	}))
	defer srv.Close()
	c := fixtureClient(t, Policy{RequestTimeout: 500 * time.Millisecond}, srv)
	req, _ := http.NewRequest("GET", "http://fixture.example/fixture-secret-marker", nil)
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	<-reached
	_, err = io.ReadAll(resp.Body)
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("public body error %v is not safe timeout", err)
	}
	assertSafeError(t, err, "fixture.example")
}

// The transport still exchanges a real response; this injected connection
// exposes an unsafe low-level read failure once the fixture closes early.
type unsafeReadConn struct{ net.Conn }

func (c unsafeReadConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if err != nil {
		return n, &url.Error{Op: "read", URL: "http://fixture.example/fixture-secret-marker", Err: errors.New("fixture-secret-marker")}
	}
	return n, nil
}
func TestPublicBodySanitizesInjectedReadFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, buf, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		buf.WriteString("HTTP/1.1 200 OK\r\nContent-Length: 100\r\n\r\nfixture-secret-marker")
		buf.Flush()
	}))
	defer srv.Close()
	c, err := NewWithDependencies(Policy{}, Dependencies{Resolver: resolverFunc(func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
	}), DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		host, _, _ := net.SplitHostPort(address)
		if host != "93.184.216.34" {
			t.Error("dial was not pinned")
		}
		conn, err := (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
		if err != nil {
			return nil, err
		}
		return unsafeReadConn{conn}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseIdleConnections()
	req, _ := http.NewRequest("GET", "http://fixture.example/fixture-secret-marker?q=fixture-secret-marker", nil)
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.ReadAll(resp.Body)
	resp.Body.Close()
	if !errors.Is(err, ErrNetwork) {
		t.Fatalf("body error %v", err)
	}
	assertSafeError(t, err, "fixture.example")
	if errors.Unwrap(err) != nil {
		t.Fatal("public body exposes an underlying error")
	}
}

func TestResponseHeaderLimitAndNon2xxResponse(t *testing.T) {
	for _, oversized := range []bool{false, true} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if oversized {
				w.Header().Set("X-Large", strings.Repeat("a", 65<<10))
			}
			w.WriteHeader(503)
			io.WriteString(w, "actual service failure")
		}))
		c := fixtureClient(t, Policy{}, srv)
		req, _ := http.NewRequest("GET", "http://fixture.example/", nil)
		resp, err := c.DoNoRedirect(req)
		if oversized {
			assertSafeError(t, err, "fixture.example")
		} else {
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			if err != nil || resp.StatusCode != 503 || string(body) != "actual service failure" {
				t.Fatalf("status/body/error %v %q %v", resp.StatusCode, body, err)
			}
		}
		c.CloseIdleConnections()
		srv.Close()
	}
}

func TestReadLimitClosesOriginalBody(t *testing.T) {
	body := &trackingBody{Reader: strings.NewReader("oversized")}
	bounded := &boundedBody{source: body, remaining: 3}
	_, err := io.ReadAll(bounded)
	if !errors.Is(err, ErrResponseTooLarge) || !body.closed {
		t.Fatalf("error %v closed %v", err, body.closed)
	}
}

type trackingBody struct {
	io.Reader
	closed bool
}

func (b *trackingBody) Close() error { b.closed = true; return nil }

func TestPublicBodyCancellationUsesSafeError(t *testing.T) {
	reached := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		io.WriteString(w, "fixture-secret-marker")
		w.(http.Flusher).Flush()
		close(reached)
		<-r.Context().Done()
	}))
	defer srv.Close()
	c := fixtureClient(t, Policy{}, srv)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", "http://fixture.example/fixture-secret-marker", nil)
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	<-reached
	cancel()
	_, err = io.ReadAll(resp.Body)
	if !errors.Is(err, ErrCanceled) {
		t.Fatalf("public body error %v", err)
	}
	assertSafeError(t, err, "fixture.example")
}

func TestDialTimeoutAndCancellationAreSafe(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		entered := make(chan struct{})
		c, err := NewWithDependencies(Policy{DialTimeout: 50 * time.Millisecond}, Dependencies{DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			close(entered)
			<-ctx.Done()
			return nil, errors.New("fixture.example fixture-secret-marker")
		}})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { _, err := c.DialContext(ctx, "tcp", "93.184.216.34:80"); done <- err }()
		<-entered
		if cancelled {
			cancel()
		}
		err = <-done
		cancel()
		want := ErrTimeout
		if cancelled {
			want = ErrCanceled
		}
		if !errors.Is(err, want) {
			t.Fatalf("error %v", err)
		}
		assertSafeError(t, err, "fixture.example")
		c.CloseIdleConnections()
	}
}

func TestResponseBodyReadAndCloseConcurrent(t *testing.T) {
	for range 100 {
		source := &concurrentBody{closed: make(chan struct{})}
		body := &boundedBody{source: source, remaining: 1024}
		start := make(chan struct{})
		done := make(chan struct{}, 2)
		go func() { <-start; _, _ = body.Read(make([]byte, 1)); done <- struct{}{} }()
		go func() { <-start; _ = body.Close(); done <- struct{}{} }()
		close(start)
		<-done
		<-done
	}
}

type concurrentBody struct {
	closed chan struct{}
	once   sync.Once
}

func (b *concurrentBody) Read([]byte) (int, error) {
	<-b.closed
	return 0, errors.New("fixture-secret-marker")
}
func (b *concurrentBody) Close() error { b.once.Do(func() { close(b.closed) }); return nil }

func TestBodylessRedirectDoesNotInvokeReplayCallback(t *testing.T) {
	var replayCalls atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if len(b) != 0 {
			t.Errorf("redirect acquired a new body %q", b)
		}
		io.WriteString(w, "bodyless target content")
	}))
	defer target.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, fixtureURL(target, "second.example", "/final"), 307)
	}))
	defer source.Close()
	c := routingClient(t, Policy{}, nil)
	req, _ := http.NewRequest("GET", fixtureURL(source, "fixture.example", "/start"), nil)
	req.GetBody = func() (io.ReadCloser, error) {
		replayCalls.Add(1)
		return io.NopCloser(strings.NewReader("fixture-secret-marker")), nil
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || string(b) != "bodyless target content" {
		t.Fatalf("body %q error %v", b, err)
	}
	if replayCalls.Load() != 0 {
		t.Fatal("bodyless redirect invoked replay callback")
	}
}

func TestRedirectHardLimitAndLowerPolicyLimit(t *testing.T) {
	for _, tt := range []struct {
		name          string
		max, requests int
	}{{"above-five", 10, 6}, {"lower-limit", 2, 3}} {
		t.Run(tt.name, func(t *testing.T) {
			var received atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { received.Add(1); http.Redirect(w, r, "/next", 302) }))
			defer srv.Close()
			c := fixtureClient(t, Policy{MaxRedirects: tt.max}, srv)
			req, _ := http.NewRequest("GET", "http://fixture.example/fixture-secret-marker", nil)
			_, err := c.Do(req)
			if !errors.Is(err, ErrRejected) {
				t.Fatalf("error %v", err)
			}
			if received.Load() != int32(tt.requests) {
				t.Fatalf("requests %d expected %d (initial + accepted redirects)", received.Load(), tt.requests)
			}
			assertSafeError(t, err, "fixture.example")
		})
	}
}

type requestTrackingBody struct {
	closeError error
	reader     io.Reader
	length     int64
	bytesRead  atomic.Int64
	closes     atomic.Int32
	premature  atomic.Bool
	closed     chan struct{}
	closeOnce  sync.Once
}

func newRequestTrackingBody(content string) *requestTrackingBody {
	return &requestTrackingBody{reader: strings.NewReader(content), length: int64(len(content)), closed: make(chan struct{})}
}
func (b *requestTrackingBody) Read(p []byte) (int, error) {
	if b.closes.Load() != 0 {
		return 0, errors.New("fixture.example fixture-secret-marker body closed")
	}
	n, err := b.reader.Read(p)
	b.bytesRead.Add(int64(n))
	return n, err
}
func (b *requestTrackingBody) Close() error {
	b.closes.Add(1)
	if b.bytesRead.Load() < b.length {
		b.premature.Store(true)
	}
	b.closeOnce.Do(func() { close(b.closed) })
	return b.closeError
}

func TestRequestBodyClosedOnPreflightFailures(t *testing.T) {
	for _, entry := range []string{"Do", "DoNoRedirect"} {
		for _, method := range []string{"POST", "GET"} {
			for _, stage := range []string{"dns-error", "mixed-private", "dns-empty", "dns-too-many", "invalid-url", "missing-url", "invalid-host", "host-authority", "header-authority"} {
				t.Run(entry+"/"+method+"/"+stage, func(t *testing.T) {
					body := newRequestTrackingBody("fixture-secret-marker request content")
					body.closeError = &url.Error{Op: "close", URL: "http://fixture.example/fixture-secret-marker", Err: errors.New("fixture-secret-marker")}
					var dials atomic.Int32
					c, err := NewWithDependencies(Policy{}, Dependencies{Resolver: resolverFunc(func(context.Context, string, string) ([]netip.Addr, error) {
						switch stage {
						case "dns-error":
							return nil, &url.Error{Op: "lookup", URL: "http://fixture.example/fixture-secret-marker", Err: errors.New("fixture-secret-marker")}
						case "mixed-private":
							return []netip.Addr{netip.MustParseAddr("93.184.216.34"), netip.MustParseAddr("127.0.0.1")}, nil
						case "dns-empty":
							return nil, nil
						case "dns-too-many":
							addresses := make([]netip.Addr, 65)
							for i := range addresses {
								addresses[i] = netip.MustParseAddr("93.184.216.34")
							}
							return addresses, nil
						}
						return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
					}), DialContext: func(context.Context, string, string) (net.Conn, error) {
						dials.Add(1)
						return nil, errors.New("fixture.example fixture-secret-marker unexpected dial")
					}})
					if err != nil {
						t.Fatal(err)
					}
					defer c.CloseIdleConnections()
					req, _ := http.NewRequest(method, "http://fixture.example/fixture-secret-marker?q=fixture-secret-marker", body)
					switch stage {
					case "invalid-url":
						req.URL.Scheme = "ftp"
					case "missing-url":
						req.URL = nil
					case "invalid-host":
						req.Host = "other.example"
					case "host-authority":
						req.Host = "fixture.example/fixture-secret-marker"
					case "header-authority":
						req.Header["host"] = []string{"fixture.example?secret=fixture-secret-marker"}
					}
					if entry == "Do" {
						_, err = c.Do(req)
					} else {
						_, err = c.DoNoRedirect(req)
					}
					assertSafeError(t, err, "fixture.example")
					want := ErrRejected
					if stage == "dns-error" {
						want = ErrNetwork
					}
					if !errors.Is(err, want) {
						t.Errorf("error %v want %v", err, want)
					}
					if dials.Load() != 0 {
						t.Errorf("preflight failure dialed %d times", dials.Load())
					}
					if body.closes.Load() != 1 {
						t.Errorf("request body closed %d times; want once", body.closes.Load())
					}
					if body.bytesRead.Load() != 0 {
						t.Errorf("preflight consumed %d body bytes", body.bytesRead.Load())
					}
				})
			}
		}
	}
}

func TestRequestBodyTransportOwnsSuccessfulBody(t *testing.T) {
	for _, entry := range []string{"Do", "DoNoRedirect"} {
		for _, method := range []string{"POST", "GET"} {
			t.Run(entry+"/"+method, func(t *testing.T) {
				const content = "complete actual request body fixture-secret-marker"
				received := make(chan string, 1)
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					b, err := io.ReadAll(r.Body)
					if err != nil {
						t.Error(err)
					}
					received <- string(b)
					io.WriteString(w, "actual body receipt response")
				}))
				defer srv.Close()
				c := fixtureClient(t, Policy{}, srv)
				body := newRequestTrackingBody(content)
				req, _ := http.NewRequest(method, "http://fixture.example/body", body)
				req.ContentLength = int64(len(content))
				var resp *http.Response
				var err error
				if entry == "Do" {
					resp, err = c.Do(req)
				} else {
					resp, err = c.DoNoRedirect(req)
				}
				if err != nil {
					t.Fatal(err)
				}
				response, err := io.ReadAll(resp.Body)
				resp.Body.Close()
				if err != nil || string(response) != "actual body receipt response" {
					t.Fatalf("response %q error %v", response, err)
				}
				if got := <-received; got != content {
					t.Fatalf("server received %q", got)
				}
				select {
				case <-body.closed:
				case <-time.After(3 * time.Second):
					t.Fatal("Transport did not close request body")
				}
				if body.closes.Load() != 1 || body.premature.Load() || body.bytesRead.Load() != int64(len(content)) {
					t.Fatalf("closes=%d premature=%v bytes=%d", body.closes.Load(), body.premature.Load(), body.bytesRead.Load())
				}
			})
		}
	}
}
