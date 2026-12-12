// Package audit records operation events and their configured request source.
package audit

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

type sourceKey struct{}
type requestSource struct{ ip string }

// Source distinguishes a request from background execution. Background work
// must use its own context rather than carry the originating HTTP request.
func Source(ctx context.Context) (source, ip string) {
	if value, ok := ctx.Value(sourceKey{}).(requestSource); ok {
		return "request", value.ip
	}
	return "system", ""
}

func trustedPrefixes(value string) ([]netip.Prefix, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}
	if value == "*" {
		// Explicitly trust every hop and use the first forwarded address.
		// This requires a controlled proxy entry point; headers alone are not proof.
		return []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0"), netip.MustParsePrefix("::/0")}, nil
	}
	var prefixes []netip.Prefix
	for _, entry := range strings.Split(value, ",") {
		entry = strings.TrimSpace(entry)
		if ip, err := netip.ParseAddr(entry); err == nil && ip.Zone() == "" {
			ip = ip.Unmap()
			prefixes = append(prefixes, netip.PrefixFrom(ip, ip.BitLen()))
		} else if prefix, err := netip.ParsePrefix(entry); err == nil && !prefix.Addr().Is4In6() {
			prefixes = append(prefixes, prefix.Masked())
		} else {
			return nil, fmt.Errorf("TRUSTED_PROXIES must be * or contain comma-separated IP addresses or CIDRs")
		}
	}
	return prefixes, nil
}

func ValidateTrustedProxies(value string) error { _, err := trustedPrefixes(value); return err }

func address(value string) (netip.Addr, bool) {
	ip, err := netip.ParseAddr(strings.TrimSpace(value))
	return ip.Unmap(), err == nil && ip.Zone() == ""
}

func clientIP(r *http.Request, prefixes []netip.Prefix) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return ""
	}
	peer = peer.WithZone("").Unmap()
	trusted := func(ip netip.Addr) bool {
		for _, prefix := range prefixes {
			if prefix.Contains(ip) {
				return true
			}
		}
		return false
	}
	if !trusted(peer) {
		return peer.String()
	}
	values := r.Header.Values("X-Forwarded-For")
	if len(values) != 0 {
		// Walk from the trusted side and stop at the first untrusted address.
		// Explicit proxy lists reject caller-supplied prefixes; * trusts all hops.
		current, count := peer, 0
		for i := len(values) - 1; i >= 0; i-- {
			remainder := values[i]
			for {
				if !trusted(current) {
					return current.String()
				}
				if count == 64 {
					return peer.String()
				}
				separator := strings.LastIndexByte(remainder, ',')
				hop := remainder[separator+1:]
				if len(hop) > 64 {
					return peer.String()
				}
				ip, ok := address(hop)
				if !ok {
					return peer.String()
				}
				current = ip
				count++
				if separator < 0 {
					break
				}
				remainder = remainder[:separator]
			}
		}
		return current.String()
	}
	if values := r.Header.Values("X-Real-IP"); len(values) == 1 {
		if ip, ok := address(values[0]); ok {
			return ip.String()
		}
	}
	return peer.String()
}

func Middleware(trustedProxies string) (func(http.Handler) http.Handler, error) {
	prefixes, err := trustedPrefixes(trustedProxies)
	if err != nil {
		return nil, err
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := context.WithValue(r.Context(), sourceKey{}, requestSource{clientIP(r, prefixes)})
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}, nil
}
