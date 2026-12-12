package audit

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClientIPTrustBoundary(t *testing.T) {
	for _, tc := range []struct{ name, trusted, peer, forwarded, real, want string }{
		{"direct ignores forged headers", "", "192.0.2.1:321", "198.51.100.9", "198.51.100.8", "192.0.2.1"},
		{"untrusted peer", "10.0.0.1", "192.0.2.1:321", "198.51.100.9", "", "192.0.2.1"},
		{"trusted proxy", "10.0.0.1", "10.0.0.1:321", "198.51.100.9", "", "198.51.100.9"},
		{"trust all reads first forwarded IP", "*", "172.18.0.1:321", "198.51.100.9, 192.0.2.2", "", "198.51.100.9"},
		{"trust all without headers uses peer", "*", "172.18.0.1:321", "", "", "172.18.0.1"},
		{"trust all normalizes mapped IPv4", " * ", "[::ffff:172.18.0.1]:321", "::ffff:198.51.100.9", "", "198.51.100.9"},
		{"trust all accepts IPv6", "*", "[2001:db8::1]:321", "2001:db8:1::9, 2001:db8::2", "", "2001:db8:1::9"},
		{"trust all rejects invalid forwarded IP", "*", "172.18.0.1:321", "not-an-ip", "", "172.18.0.1"},
		{"trust all exposes client supplied first IP", "*", "172.18.0.1:321", "203.0.113.66, 198.51.100.9", "", "203.0.113.66"},
		{"nearest untrusted hop", "10.0.0.0/24", "10.0.0.1:321", "198.51.100.9, 192.0.2.2, 10.0.0.2", "", "192.0.2.2"},
		{"all trusted hops", "10.0.0.0/24", "10.0.0.1:321", "10.0.0.3, 10.0.0.2", "", "10.0.0.3"},
		{"ipv6", "2001:db8::1", "[2001:db8::1]:321", "2001:db8:1::9", "", "2001:db8:1::9"},
		{"mapped ipv4", "10.0.0.1", "[::ffff:10.0.0.1]:321", "::ffff:198.51.100.9", "", "198.51.100.9"},
		{"real ip fallback", "10.0.0.1", "10.0.0.1:321", "", "198.51.100.9", "198.51.100.9"},
		{"untrusted malformed prefix cannot hide client", "10.0.0.1", "10.0.0.1:321", "unknown, 198.51.100.9", "198.51.100.8", "198.51.100.9"},
		{"invalid trusted boundary", "10.0.0.1", "10.0.0.1:321", "198.51.100.9, unknown", "", "10.0.0.1"},
		{"port not an ip", "10.0.0.1", "10.0.0.1:321", "198.51.100.9:80", "", "10.0.0.1"},
		{"empty hop", "10.0.0.1", "10.0.0.1:321", "198.51.100.9,", "", "10.0.0.1"},
		{"large untrusted prefix", "10.0.0.1", "10.0.0.1:321", strings.Repeat("x", 16384) + ",198.51.100.9", "", "198.51.100.9"},
		{"invalid peer", "10.0.0.1", "invalid", "198.51.100.9", "", ""},
		{"oversized chain", "10.0.0.1", "10.0.0.1:321", strings.Repeat("198.51.100.9,", 65) + "198.51.100.9", "", "198.51.100.9"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			middleware, err := Middleware(tc.trusted)
			if err != nil {
				t.Fatal(err)
			}
			r := httptest.NewRequest("POST", "/", nil)
			r.RemoteAddr = tc.peer
			if tc.forwarded != "" {
				r.Header.Set("X-Forwarded-For", tc.forwarded)
			}
			if tc.real != "" {
				r.Header.Set("X-Real-IP", tc.real)
			}
			middleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				source, ip := Source(r.Context())
				if source != "request" || ip != tc.want {
					t.Fatalf("got %s %q want request %q", source, ip, tc.want)
				}
				if r.RemoteAddr != tc.peer {
					t.Fatal("changed socket peer")
				}
			})).ServeHTTP(httptest.NewRecorder(), r)
		})
	}
}

func TestBackgroundSourceAndInvalidTrustConfig(t *testing.T) {
	if source, ip := Source(context.Background()); source != "system" || ip != "" {
		t.Fatal(source, ip)
	}
	for _, value := range []string{"hostname.test", "10.0.0.1:8080", "10.0.0.0/99", "10.0.0.1,,10.0.0.2", "*,10.0.0.1"} {
		if _, err := Middleware(value); err == nil {
			t.Fatal("accepted invalid trusted proxies", value)
		}
	}
	if _, err := Middleware(" 10.0.0.1, 2001:db8::/64 "); err != nil {
		t.Fatal(err)
	}
}

func TestForwardedMultipleHeadersAndTrustedHopLimit(t *testing.T) {
	for _, tc := range []struct {
		name   string
		values []string
		want   string
	}{
		{"multiple header values", []string{"unknown, 198.51.100.9", "10.0.0.2"}, "198.51.100.9"},
		{"64 verified hops", []string{"198.51.100.9," + strings.Repeat("10.0.0.2,", 62) + "10.0.0.2"}, "198.51.100.9"},
		{"65 trusted hops exceed budget", []string{"198.51.100.9," + strings.Repeat("10.0.0.2,", 63) + "10.0.0.2"}, "10.0.0.1"},
		{"large untrusted prefix", []string{strings.Repeat("x", 16384) + ",198.51.100.9"}, "198.51.100.9"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			middleware, err := Middleware("10.0.0.0/24")
			if err != nil {
				t.Fatal(err)
			}
			r := httptest.NewRequest("POST", "/", nil)
			r.RemoteAddr = "10.0.0.1:321"
			for _, value := range tc.values {
				r.Header.Add("X-Forwarded-For", value)
			}
			middleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				_, ip := Source(r.Context())
				if ip != tc.want {
					t.Fatal(ip, tc.want)
				}
			})).ServeHTTP(httptest.NewRecorder(), r)
		})
	}
}
