package outbound

import (
	"io"
	"sync"
	"sync/atomic"
)

// boundedBody probes one extra byte at the boundary, rather than silently
// presenting an oversized response as a successfully truncated body.
type boundedBody struct {
	source    io.ReadCloser
	remaining int64
	terminal  error
	closed    atomic.Bool
	closeOnce sync.Once
	closeErr  error
}

func (b *boundedBody) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if b.terminal != nil {
		return 0, b.terminal
	}
	if b.closed.Load() {
		return 0, ErrNetwork
	}
	if int64(len(p)) > b.remaining {
		p = p[:int(b.remaining)]
	}
	n, err := b.source.Read(p)
	b.remaining -= int64(n)
	if err != nil {
		if err == io.EOF {
			b.terminal = io.EOF
		} else {
			b.terminal = sanitizeError(err)
			b.closeSource()
		}
		return n, b.terminal
	}
	if b.remaining == 0 {
		var extra [1]byte
		count, probeError := io.ReadFull(b.source, extra[:])
		if count > 0 {
			b.terminal = ErrResponseTooLarge
			b.closeSource()
			return n, b.terminal
		}
		if probeError == io.EOF {
			b.terminal = io.EOF
			return n, nil
		}
		b.terminal = sanitizeError(probeError)
		b.closeSource()
		return n, b.terminal
	}
	return n, nil
}
func (b *boundedBody) closeSource() {
	b.closeOnce.Do(func() {
		b.closed.Store(true)
		b.closeErr = sanitizeError(b.source.Close())
	})
}
func (b *boundedBody) Close() error {
	b.closeSource()
	return b.closeErr
}

// safeBody is applied after http.Client.Do, whose timeout body wrapper may
// otherwise wrap safe transport errors again during later reads.
type safeBody struct{ source io.ReadCloser }

func (b *safeBody) Read(p []byte) (int, error) {
	n, err := b.source.Read(p)
	if err == io.EOF {
		return n, err
	}
	return n, sanitizeError(err)
}
func (b *safeBody) Close() error { return sanitizeError(b.source.Close()) }
