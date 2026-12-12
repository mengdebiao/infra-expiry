package audit

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRequestIPUsesFirstForwardedAddress(t *testing.T) {
	for _, tc := range []struct {
		name, peer string
		forwarded  []string
		real, want string
	}{
		{"forwarded address without proxy configuration", "172.18.0.1:321", []string{"198.51.100.9, 192.0.2.2"}, "", "198.51.100.9"},
		{"later malformed hop does not hide first address", "172.18.0.1:321", []string{"198.51.100.9, unknown"}, "", "198.51.100.9"},
		{"first header and first comma separated address", "172.18.0.1:321", []string{"198.51.100.9, 192.0.2.2", "203.0.113.8"}, "", "198.51.100.9"},
		{"trim first address", "172.18.0.1:321", []string{" 198.51.100.9 ,192.0.2.2"}, "", "198.51.100.9"},
		{"strip forwarded mapped IPv4 prefix", "[::ffff:172.18.0.1]:321", []string{"::ffff:198.51.100.9"}, "", "198.51.100.9"},
		{"forwarded IPv6", "[2001:db8::1]:321", []string{"2001:db8:1::9, 2001:db8::2"}, "", "2001:db8:1::9"},
		{"no header falls back to socket address", "192.0.2.1:321", nil, "198.51.100.8", "192.0.2.1"},
		{"empty header falls back to socket address", "192.0.2.1:321", []string{""}, "", "192.0.2.1"},
		{"socket mapped IPv4", "[::ffff:192.0.2.1]:321", nil, "", "192.0.2.1"},
		{"socket IPv6", "[2001:db8::1]:321", nil, "", "2001:db8::1"},
		{"forwarded address does not require socket parsing", "", []string{"198.51.100.9"}, "", "198.51.100.9"},
		{"later hops do not impose a chain limit", "172.18.0.1:321", []string{"198.51.100.9," + strings.Repeat("192.0.2.2,", 65) + "192.0.2.2"}, "", "198.51.100.9"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/", nil)
			r.RemoteAddr = tc.peer
			for _, value := range tc.forwarded {
				r.Header.Add("X-Forwarded-For", value)
			}
			if tc.real != "" {
				r.Header.Set("X-Real-IP", tc.real)
			}
			Middleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				source, ip := Source(r.Context())
				if source != "request" || ip != tc.want {
					t.Fatalf("got %s %q, want request %q", source, ip, tc.want)
				}
				if r.RemoteAddr != tc.peer {
					t.Fatal("changed socket peer")
				}
			})).ServeHTTP(httptest.NewRecorder(), r)
		})
	}
}

func TestBackgroundSource(t *testing.T) {
	if source, ip := Source(context.Background()); source != "system" || ip != "" {
		t.Fatal(source, ip)
	}
}
