// Package outbound provides bounded HTTP requests to explicitly validated targets.
package outbound

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"net/netip"
	"time"
)

type Policy struct {
	AllowPrivateNetworks bool
	RequestTimeout       time.Duration
	DialTimeout          time.Duration
	MaxResponseBytes     int64
	MaxRedirects         int
}

type Resolver interface {
	LookupNetIP(context.Context, string, string) ([]netip.Addr, error)
}
type Dependencies struct {
	Resolver    Resolver
	DialContext func(context.Context, string, string) (net.Conn, error)
	RootCAs     *x509.CertPool
}

// These errors intentionally have no underlying error chain or target details.
var (
	ErrRejected         error = &safeError{message: "outbound: target or request rejected"}
	ErrTimeout          error = &safeError{message: "outbound: request timed out", timeout: true}
	ErrCanceled         error = &safeError{message: "outbound: request canceled"}
	ErrResponseTooLarge error = &safeError{message: "outbound: response exceeds size limit"}
	ErrNetwork          error = &safeError{message: "outbound: request failed"}
	errPolicy           error = &safeError{message: "outbound: invalid policy"}
)

type safeError struct {
	message string
	timeout bool
}

func (e *safeError) Error() string   { return e.message }
func (e *safeError) Timeout() bool   { return e.timeout }
func (e *safeError) Temporary() bool { return false }

func sanitizeError(err error) error {
	if err == nil {
		return nil
	}
	for _, safe := range []error{ErrRejected, ErrResponseTooLarge, ErrCanceled, ErrTimeout, ErrNetwork, errPolicy} {
		if errors.Is(err, safe) {
			return safe
		}
	}
	if errors.Is(err, context.Canceled) {
		return ErrCanceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return ErrTimeout
	}
	var networkError net.Error
	if errors.As(err, &networkError) && networkError.Timeout() {
		return ErrTimeout
	}
	return ErrNetwork
}
func defaults(p Policy) (Policy, error) {
	if p.RequestTimeout < 0 || p.DialTimeout < 0 || p.MaxResponseBytes < 0 || p.MaxRedirects < 0 {
		return Policy{}, errPolicy
	}
	if p.RequestTimeout == 0 {
		p.RequestTimeout = 10 * time.Second
	}
	if p.DialTimeout == 0 {
		p.DialTimeout = 5 * time.Second
	}
	if p.MaxResponseBytes == 0 {
		p.MaxResponseBytes = 2 << 20
	}
	if p.MaxRedirects == 0 || p.MaxRedirects > 5 {
		p.MaxRedirects = 5
	}
	return p, nil
}
