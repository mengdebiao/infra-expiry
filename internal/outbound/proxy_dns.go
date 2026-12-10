package outbound

import (
	"bufio"
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ResolverViaProxy tunnels only DNS-over-TCP to a fixed public resolver. HTTP
// requests still use validated, pinned destination IPs and never use this proxy.
// The proxy origin is deployment configuration, never an asset or API input.
func ResolverViaProxy(raw string) (*net.Resolver, error) {
	u, e := NormalizeURL(raw)
	if e != nil || u.User != nil || u.RawQuery != "" || strings.Trim(u.Path, "/") != "" {
		return nil, ErrRejected
	}
	return &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		port := u.Port()
		if port == "" {
			port = "80"
			if u.Scheme == "https" {
				port = "443"
			}
		}
		conn, e := (&net.Dialer{Timeout: 8 * time.Second}).DialContext(ctx, "tcp", net.JoinHostPort(u.Hostname(), port))
		if e != nil {
			return nil, sanitizeError(e)
		}
		rawConn := conn
		stop := context.AfterFunc(ctx, func() { rawConn.Close() })
		ok := false
		defer func() {
			if !ok {
				stop()
				conn.Close()
			}
		}()
		deadline := time.Now().Add(8 * time.Second)
		if at, yes := ctx.Deadline(); yes && at.Before(deadline) {
			deadline = at
		}
		conn.SetDeadline(deadline)
		if u.Scheme == "https" {
			secure := tls.Client(conn, &tls.Config{ServerName: u.Hostname(), MinVersion: tls.VersionTLS12})
			if e = secure.HandshakeContext(ctx); e != nil {
				return nil, sanitizeError(e)
			}
			conn = secure
		}
		request := &http.Request{Method: "CONNECT", URL: &url.URL{Opaque: "1.1.1.1:53"}, Host: "1.1.1.1:53", Header: make(http.Header)}
		if e = request.Write(conn); e != nil {
			return nil, sanitizeError(e)
		}
		headerLimit := &io.LimitedReader{R: conn, N: 16385}
		reader := bufio.NewReaderSize(headerLimit, 4096)
		response, e := http.ReadResponse(reader, request)
		if headerLimit.N <= 0 {
			return nil, ErrResponseTooLarge
		}
		if e != nil {
			return nil, sanitizeError(e)
		}
		if response.StatusCode != 200 {
			return nil, ErrNetwork
		}
		// The response headers are bounded; the DNS parser controls framing and
		// message size after the tunnel has been established.
		headerLimit.N = 1<<63 - 1
		ok = true
		return &dnsTunnel{Conn: conn, reader: reader, stop: stop}, nil
	}}, nil
}

type dnsTunnel struct {
	net.Conn
	reader *bufio.Reader
	stop   func() bool
}

func (c *dnsTunnel) Read(b []byte) (int, error) { return c.reader.Read(b) }
func (c *dnsTunnel) Close() error               { c.stop(); return c.Conn.Close() }
