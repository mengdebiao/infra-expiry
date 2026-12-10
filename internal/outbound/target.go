package outbound

import (
	"context"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/net/idna"
)

// This conservative release-time list intentionally includes entire special
// protocol blocks, even where a block contains globally reachable exceptions.
var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("::/128"),
	netip.MustParsePrefix("::1/128"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("100:0:0:1::/64"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
	netip.MustParsePrefix("5f00::/16"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("ff00::/8"),
}
var privatePrefixes = []netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("fc00::/7"),
}

// NormalizeURL canonicalizes HTTP(S) authorities while preserving path and query.
// Rejections never include the supplied URL.
func NormalizeURL(raw string) (*url.URL, error) {
	if len(raw) > 8192 || strings.Contains(raw, "#") || hasControl(raw) {
		return nil, ErrRejected
	}
	decoded, err := url.QueryUnescape(raw)
	if err != nil || hasControl(decoded) {
		return nil, ErrRejected
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Opaque != "" || u.Host == "" {
		return nil, ErrRejected
	}
	u.Scheme = strings.ToLower(u.Scheme)
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, ErrRejected
	}
	host, port, explicit, err := splitAuthority(u.Host)
	if err != nil {
		return nil, ErrRejected
	}
	if explicit {
		value, err := strconv.Atoi(port)
		if err != nil || value < 1 || value > 65535 {
			return nil, ErrRejected
		}
		port = strconv.Itoa(value)
	}
	if strings.Contains(host, "%") || host == "" {
		return nil, ErrRejected
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if addr.Zone() != "" {
			return nil, ErrRejected
		}
		host = addr.Unmap().String()
	} else {
		host, err = idna.Lookup.ToASCII(host)
		if err != nil {
			return nil, ErrRejected
		}
		host = strings.ToLower(strings.TrimSuffix(host, "."))
		if len(host) == 0 || len(host) > 253 {
			return nil, ErrRejected
		}
		for _, label := range strings.Split(host, ".") {
			if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
				return nil, ErrRejected
			}
			for _, ch := range label {
				if ch != '-' && (ch < 'a' || ch > 'z') && (ch < '0' || ch > '9') {
					return nil, ErrRejected
				}
			}
		}
	}
	if explicit {
		u.Host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		u.Host = "[" + host + "]"
	} else {
		u.Host = host
	}
	if len(u.String()) > 8192 {
		return nil, ErrRejected
	}
	return u, nil
}
func hasControl(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}
func splitAuthority(authority string) (host, port string, explicit bool, err error) {
	if strings.HasPrefix(authority, "[") {
		end := strings.IndexByte(authority, ']')
		if end < 0 {
			return "", "", false, ErrRejected
		}
		host = authority[1:end]
		if _, e := netip.ParseAddr(host); e != nil {
			return "", "", false, ErrRejected
		}
		suffix := authority[end+1:]
		if suffix == "" {
			return host, "", false, nil
		}
		if !strings.HasPrefix(suffix, ":") || len(suffix) == 1 {
			return "", "", false, ErrRejected
		}
		return host, suffix[1:], true, nil
	}
	if strings.ContainsAny(authority, "[]") || strings.Count(authority, ":") > 1 {
		return "", "", false, ErrRejected
	}
	if i := strings.LastIndexByte(authority, ':'); i >= 0 {
		if i == len(authority)-1 {
			return "", "", false, ErrRejected
		}
		return authority[:i], authority[i+1:], true, nil
	}
	return authority, "", false, nil
}
func (c *Client) validateAddr(addr netip.Addr) bool {
	if !addr.IsValid() || addr.Zone() != "" {
		return false
	}
	addr = addr.Unmap()
	if !addr.IsGlobalUnicast() {
		return false
	}
	if c.policy.AllowPrivateNetworks {
		for _, prefix := range privatePrefixes {
			if prefix.Contains(addr) {
				return true
			}
		}
	}
	for _, prefix := range blockedPrefixes {
		if prefix.Contains(addr) {
			return false
		}
	}
	return true
}
func (c *Client) resolve(ctx context.Context, host string) ([]netip.Addr, error) {
	if addr, err := netip.ParseAddr(host); err == nil {
		if !c.validateAddr(addr) {
			return nil, ErrRejected
		}
		return []netip.Addr{addr.Unmap()}, nil
	}
	addresses, err := c.resolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, sanitizeError(err)
	}
	if len(addresses) == 0 || len(addresses) > 64 {
		return nil, ErrRejected
	}
	validated := make([]netip.Addr, len(addresses))
	for i, addr := range addresses {
		if !c.validateAddr(addr) {
			return nil, ErrRejected
		}
		validated[i] = addr.Unmap()
	}
	return validated, nil
}
func effectivePort(u *url.URL) string {
	if port := u.Port(); port != "" {
		return port
	}
	if u.Scheme == "https" {
		return "443"
	}
	return "80"
}
func sameOrigin(a, b *url.URL) bool {
	return a.Scheme == b.Scheme && a.Hostname() == b.Hostname() && effectivePort(a) == effectivePort(b)
}

func authorityOnly(u *url.URL) bool { return u.Path == "" && u.RawQuery == "" && !u.ForceQuery }
