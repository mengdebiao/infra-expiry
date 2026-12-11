package platform

import (
	"context"
	"log/slog"
	"sync"

	"github.com/pressly/goose/v3"
)

type startupLoggerKey struct{}

// Startup logging is scoped to the serving process. Maintenance commands and
// callers without this context keep their existing machine-readable output.
func WithStartupLogger(ctx context.Context, logger *slog.Logger) context.Context {
	return context.WithValue(ctx, startupLoggerKey{}, logger)
}

func StartupLogger(ctx context.Context) *slog.Logger {
	logger, _ := ctx.Value(startupLoggerKey{}).(*slog.Logger)
	return logger
}

func LogStartup(ctx context.Context, message string, args ...any) {
	if logger := StartupLogger(ctx); logger != nil {
		logger.InfoContext(ctx, message, args...)
	}
}

type StartupError struct {
	Stage string
	Err   error
}

func (e *StartupError) Error() string { return e.Err.Error() }
func (e *StartupError) Unwrap() error { return e.Err }

func startupFailure(stage string, err error) error {
	return &StartupError{Stage: stage, Err: err}
}

type migrationLogState struct {
	mu      sync.Mutex
	started map[int64]bool
}

// Goose's structured events identify the first executed statement and the
// committed result. Only allowlisted metadata is forwarded, never SQL text.
type migrationLogHandler struct {
	logger *slog.Logger
	state  *migrationLogState
}

func (h *migrationLogHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.logger.Enabled(ctx, level)
}

func (h *migrationLogHandler) Handle(ctx context.Context, record slog.Record) error {
	var source, state string
	var version int64
	var duration float64
	var statement bool
	record.Attrs(func(attr slog.Attr) bool {
		switch attr.Key {
		case "source":
			source = attr.Value.String()
		case "version":
			version = attr.Value.Int64()
		case "duration_seconds":
			duration = attr.Value.Float64()
		case "state":
			state = attr.Value.String()
		case "statement":
			statement = true
		}
		return true
	})
	if source == "" || version < 1 || (!statement && state == "") {
		return nil
	}
	h.state.mu.Lock()
	defer h.state.mu.Unlock()
	if !h.state.started[version] {
		h.logger.InfoContext(ctx, "开始执行数据库迁移", "migration", source, "version", version)
		h.state.started[version] = true
	}
	if state == "applied" || state == "empty" {
		h.logger.InfoContext(ctx, "数据库迁移执行成功", "migration", source, "version", version, "duration_ms", int64(duration*1000))
	}
	return nil
}

func (h *migrationLogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &migrationLogHandler{logger: slog.New(h.logger.Handler().WithAttrs(attrs)), state: h.state}
}

func (h *migrationLogHandler) WithGroup(name string) slog.Handler {
	return &migrationLogHandler{logger: h.logger.WithGroup(name), state: h.state}
}

func migrationLogOptions(ctx context.Context) []goose.ProviderOption {
	if logger := StartupLogger(ctx); logger != nil {
		bridge := &migrationLogHandler{logger: logger, state: &migrationLogState{started: map[int64]bool{}}}
		return []goose.ProviderOption{goose.WithVerbose(true), goose.WithSlog(slog.New(bridge))}
	}
	return nil
}
