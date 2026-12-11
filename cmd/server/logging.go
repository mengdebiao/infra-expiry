package main

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/mengdebiao/infra-expiry/internal/platform"
)

const logTimeLayout = "2006-01-02 15:04:05.000"

type logOutput struct {
	mu  sync.Mutex
	out io.Writer
}

// Derived handlers share the output lock, keeping the prefix and structured
// fields of each concurrent record together. slog still formats all attributes.
type timestampHandler struct {
	text     slog.Handler
	output   *logOutput
	location *time.Location
}

func (h *timestampHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.text.Enabled(ctx, level)
}

func (h *timestampHandler) Handle(ctx context.Context, record slog.Record) error {
	h.output.mu.Lock()
	defer h.output.mu.Unlock()
	if !record.Time.IsZero() {
		if _, err := io.WriteString(h.output.out, record.Time.In(h.location).Format(logTimeLayout)+" "); err != nil {
			return err
		}
	}
	record.Time = time.Time{}
	return h.text.Handle(ctx, record)
}

func (h *timestampHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &timestampHandler{text: h.text.WithAttrs(attrs), output: h.output, location: h.location}
}

func (h *timestampHandler) WithGroup(name string) slog.Handler {
	return &timestampHandler{text: h.text.WithGroup(name), output: h.output, location: h.location}
}

func newLogger(out io.Writer, cfg platform.Config) (*slog.Logger, error) {
	location, err := cfg.BusinessLocation()
	if err != nil {
		return nil, err
	}
	return slog.New(&timestampHandler{
		text: slog.NewTextHandler(out, nil), output: &logOutput{out: out}, location: location,
	}), nil
}

// Configuration failures need timestamps too. An invalid business timezone
// cannot be used, so that diagnostic explicitly identifies its UTC fallback.
func configurationLogger(out io.Writer, cfg platform.Config) *slog.Logger {
	logger, err := newLogger(out, cfg)
	if err == nil {
		return logger
	}
	logger, _ = newLogger(out, platform.Config{BusinessTimezone: "UTC"})
	return logger.With("timezone", "UTC", "timezone_fallback", true)
}
