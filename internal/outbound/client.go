package outbound

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"
)

// Client keeps its transport private so all entry points apply target policy.
type Client struct {
	policy    Policy
	resolver  Resolver
	dial      func(context.Context, string, string) (net.Conn, error)
	transport *http.Transport
}

func New(p Policy) (*Client, error) { return NewWithDependencies(p, Dependencies{}) }
func NewWithDependencies(p Policy, deps Dependencies) (*Client, error) {
	p, err := defaults(p)
	if err != nil {
		return nil, err
	}
	if deps.Resolver == nil {
		deps.Resolver = net.DefaultResolver
	}
	if deps.DialContext == nil {
		deps.DialContext = (&net.Dialer{Timeout: p.DialTimeout}).DialContext
	}
	c := &Client{policy: p, resolver: deps.Resolver, dial: deps.DialContext}
	var tlsConfig *tls.Config
	if deps.RootCAs != nil {
		tlsConfig = &tls.Config{RootCAs: deps.RootCAs.Clone()}
	}
	c.transport = &http.Transport{
		Proxy:                  nil,
		DialContext:            c.DialContext,
		TLSClientConfig:        tlsConfig,
		TLSHandshakeTimeout:    p.DialTimeout,
		MaxResponseHeaderBytes: 64 << 10,
		MaxIdleConns:           16,
		MaxIdleConnsPerHost:    2,
		IdleConnTimeout:        30 * time.Second,
	}
	return c, nil
}
func (c *Client) CloseIdleConnections() { c.transport.CloseIdleConnections() }

type pinnedTarget struct {
	host, port string
	addresses  []netip.Addr
}
type pinnedKey struct{}

func (c *Client) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	if network != "tcp" && network != "tcp4" && network != "tcp6" {
		return nil, ErrRejected
	}
	u, err := NormalizeURL("http://" + address)
	if err != nil || u.Port() == "" || !authorityOnly(u) {
		return nil, ErrRejected
	}
	ctx, cancel := context.WithTimeout(ctx, c.policy.DialTimeout)
	defer cancel()
	host, port := u.Hostname(), u.Port()
	var addresses []netip.Addr
	if pinned, ok := ctx.Value(pinnedKey{}).(pinnedTarget); ok && pinned.host == host && pinned.port == port {
		addresses = pinned.addresses
	} else {
		addresses, err = c.resolve(ctx, host)
		if err != nil {
			return nil, sanitizeError(err)
		}
	}
	var lastError error = ErrRejected
	for _, addr := range addresses {
		if (network == "tcp4" && !addr.Is4()) || (network == "tcp6" && addr.Is4()) {
			continue
		}
		conn, dialError := c.dial(ctx, network, net.JoinHostPort(addr.String(), port))
		if dialError == nil {
			return conn, nil
		}
		if conn != nil {
			_ = conn.Close()
		}
		lastError = sanitizeError(dialError)
		if ctx.Err() != nil {
			return nil, sanitizeError(ctx.Err())
		}
	}
	return nil, lastError
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }
func (c *Client) roundTrip(req *http.Request) (*http.Response, error) {
	normalized, err := normalizeRequest(req)
	if err != nil {
		closeUnsentRequestBody(req)
		return nil, err
	}
	ctx, cancel := context.WithTimeout(normalized.Context(), c.policy.DialTimeout)
	addresses, err := c.resolve(ctx, normalized.URL.Hostname())
	cancel()
	if err != nil {
		closeUnsentRequestBody(normalized)
		return nil, sanitizeError(err)
	}
	normalized = normalized.WithContext(context.WithValue(normalized.Context(), pinnedKey{}, pinnedTarget{host: normalized.URL.Hostname(), port: effectivePort(normalized.URL), addresses: addresses}))
	resp, err := c.transport.RoundTrip(normalized)
	if err != nil {
		return nil, sanitizeError(err)
	}
	if resp.ContentLength > c.policy.MaxResponseBytes {
		_ = resp.Body.Close()
		return nil, ErrResponseTooLarge
	}
	resp.Body = &boundedBody{source: resp.Body, remaining: c.policy.MaxResponseBytes}
	return resp, nil
}

// Before transport handoff this layer owns the request body. A close error
// must not replace the already classified, safe request failure.
func closeUnsentRequestBody(req *http.Request) {
	if req != nil && req.Body != nil {
		_ = req.Body.Close()
	}
}

func normalizeRequest(req *http.Request) (*http.Request, error) {
	if req == nil || req.URL == nil {
		return nil, ErrRejected
	}
	u, err := NormalizeURL(req.URL.String())
	if err != nil {
		return nil, err
	}
	if req.Host != "" {
		override, err := NormalizeURL(u.Scheme + "://" + req.Host)
		if err != nil || !authorityOnly(override) || !sameOrigin(u, override) {
			return nil, ErrRejected
		}
	}
	for key, values := range req.Header {
		if strings.EqualFold(key, "Host") {
			for _, value := range values {
				override, err := NormalizeURL(u.Scheme + "://" + value)
				if err != nil || !authorityOnly(override) || !sameOrigin(u, override) {
					return nil, ErrRejected
				}
			}
		}
	}
	cloned := req.Clone(req.Context())
	cloned.URL = u
	cloned.Host = u.Host
	stripHeaders(cloned.Header, "Referer", "Host")
	return cloned, nil
}
func stripHeaders(headers http.Header, names ...string) {
	for key := range headers {
		for _, name := range names {
			if strings.EqualFold(key, name) {
				delete(headers, key)
				break
			}
		}
	}
}

// Do follows redirects only for GET/HEAD requests with no body.
func (c *Client) Do(req *http.Request) (*http.Response, error) { return c.do(req, false) }

// DoNoRedirect returns the original response, including all 3xx responses.
// Use it for sensitive supplier calls; adapters must also check status codes.
func (c *Client) DoNoRedirect(req *http.Request) (*http.Response, error) { return c.do(req, true) }
func (c *Client) do(req *http.Request, noRedirect bool) (*http.Response, error) {
	normalized, err := normalizeRequest(req)
	if err != nil {
		closeUnsentRequestBody(req)
		return nil, sanitizeError(err)
	}
	follow := !noRedirect && (normalized.Method == "GET" || normalized.Method == "HEAD" || normalized.Method == "") && (normalized.Body == nil || normalized.Body == http.NoBody)
	if follow {
		// A callback must not manufacture a body on a bodyless 307/308 hop.
		normalized.GetBody = nil
	}
	rt := roundTripFunc(c.roundTrip)
	var originalHeader http.Header
	if !follow {
		// Client.Do parses Location before CheckRedirect. Hide it during that
		// call so even a malformed Location remains an untouched 3xx response.
		rt = func(r *http.Request) (*http.Response, error) {
			resp, err := c.roundTrip(r)
			if err == nil {
				originalHeader = resp.Header
				resp.Header = resp.Header.Clone()
				stripHeaders(resp.Header, "Location")
			}
			return resp, err
		}
	}
	client := &http.Client{Transport: rt, Timeout: c.policy.RequestTimeout, CheckRedirect: func(next *http.Request, via []*http.Request) error {
		if !follow {
			return http.ErrUseLastResponse
		}
		if len(via) > c.policy.MaxRedirects {
			return ErrRejected
		}
		normalizedNext, err := normalizeRequest(next)
		if err != nil {
			return err
		}
		next.URL = normalizedNext.URL
		next.Host = normalizedNext.Host
		next.Header = normalizedNext.Header
		stripHeaders(next.Header, "Referer")
		for _, previous := range via {
			u, err := NormalizeURL(previous.URL.String())
			if err != nil {
				return ErrRejected
			}
			if !sameOrigin(u, next.URL) {
				stripHeaders(next.Header, "Authorization", "Cookie", "Proxy-Authorization")
				break
			}
		}
		return nil
	}}
	resp, err := client.Do(normalized)
	if err != nil {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		return nil, sanitizeError(err)
	}
	if originalHeader != nil {
		resp.Header = originalHeader
	}
	resp.Body = &safeBody{source: resp.Body}
	return resp, nil
}
