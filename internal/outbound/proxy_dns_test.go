package outbound

import (
	"context"
	"encoding/binary"
	"golang.org/x/net/dns/dnsmessage"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func dnsProxyFixture(t *testing.T, address [4]byte, extra ...string) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "CONNECT" || r.Host != "1.1.1.1:53" {
			t.Errorf("proxy request: %s %s", r.Method, r.Host)
			w.WriteHeader(400)
			return
		}
		conn, rw, e := w.(http.Hijacker).Hijack()
		if e != nil {
			t.Error(e)
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(3 * time.Second))
		rw.WriteString("HTTP/1.1 200 Connection Established\r\n")
		if len(extra) > 0 {
			rw.WriteString(extra[0])
		}
		rw.WriteString("\r\n")
		rw.Flush()
		var size [2]byte
		if _, e = io.ReadFull(rw, size[:]); e != nil {
			return
		}
		raw := make([]byte, int(binary.BigEndian.Uint16(size[:])))
		if _, e = io.ReadFull(rw, raw); e != nil {
			return
		}
		var message dnsmessage.Message
		if e = message.Unpack(raw); e != nil {
			t.Error(e)
			return
		}
		reply := dnsmessage.Message{Header: dnsmessage.Header{ID: message.ID, Response: true, RecursionDesired: true, RecursionAvailable: true}, Questions: message.Questions}
		for _, q := range message.Questions {
			if q.Type == dnsmessage.TypeA {
				reply.Answers = append(reply.Answers, dnsmessage.Resource{Header: dnsmessage.ResourceHeader{Name: q.Name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET, TTL: 30}, Body: &dnsmessage.AResource{A: address}})
			}
		}
		raw, e = reply.Pack()
		if e != nil {
			t.Error(e)
			return
		}
		binary.BigEndian.PutUint16(size[:], uint16(len(raw)))
		rw.Write(size[:])
		rw.Write(raw)
		rw.Flush()
	}))
	t.Cleanup(s.Close)
	return s
}
func TestProxyDNSUsesFramedTunnelAndPreservesTargetPolicy(t *testing.T) {
	proxy := dnsProxyFixture(t, [4]byte{8, 8, 8, 8})
	resolver, e := ResolverViaProxy(proxy.URL)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ips, e := resolver.LookupNetIP(ctx, "ip4", "rdap.example")
	if e != nil || len(ips) != 1 || ips[0].String() != "8.8.8.8" {
		t.Fatalf("proxy DNS %v %v", ips, e)
	}
	private := dnsProxyFixture(t, [4]byte{127, 0, 0, 1})
	resolver, e = ResolverViaProxy(private.URL)
	if e != nil {
		t.Fatal(e)
	}
	var calls atomic.Int32
	client, e := NewWithDependencies(Policy{}, Dependencies{Resolver: resolver, DialContext: func(context.Context, string, string) (net.Conn, error) { calls.Add(1); return nil, ErrNetwork }})
	if e != nil {
		t.Fatal(e)
	}
	defer client.CloseIdleConnections()
	request, _ := http.NewRequestWithContext(ctx, "GET", "https://private.example", nil)
	if _, e = client.Do(request); e != ErrRejected {
		t.Fatalf("proxy resolved private target accepted: %v", e)
	}
	if calls.Load() != 0 {
		t.Fatal("private target was dialed")
	}
}
func TestProxyDNSRejectsCredentialsAndUnexpectedEndpoints(t *testing.T) {
	for _, raw := range []string{"socks5://proxy:7897", "http://user:secret@proxy:7897", "http://proxy:7897/path", "http://proxy:7897?secret=x"} {
		if _, e := ResolverViaProxy(raw); e == nil {
			t.Errorf("invalid proxy accepted")
		}
	}
}

func TestProxyDNSRejectsOversizedConnectResponse(t *testing.T) {
	proxy := dnsProxyFixture(t, [4]byte{8, 8, 8, 8}, "X-Large: "+strings.Repeat("a", 70<<10)+"\r\n")
	resolver, e := ResolverViaProxy(proxy.URL)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, e = resolver.LookupNetIP(ctx, "ip4", "rdap.example"); e == nil {
		t.Fatal("oversized CONNECT headers accepted")
	}
}
