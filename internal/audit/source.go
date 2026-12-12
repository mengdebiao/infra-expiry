// Package audit records operation events and their request source.
package audit

import (
	"context"
	"net"
	"net/http"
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

// clientIP follows the forwarded-first request IP extraction rule. The entry
// proxy must overwrite forwarded headers; this value is not proof of identity.
func clientIP(r *http.Request) string {
	value := r.Header.Get("X-Forwarded-For")
	if value == "" {
		value = r.RemoteAddr
		if host, _, err := net.SplitHostPort(value); err == nil {
			value = host
		}
	}
	first, _, _ := strings.Cut(value, ",")
	return strings.TrimPrefix(strings.TrimSpace(first), "::ffff:")
}

func Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), sourceKey{}, requestSource{clientIP(r)})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
