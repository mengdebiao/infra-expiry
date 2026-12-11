package main

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mengdebiao/infra-expiry/internal/platform"
)

func TestLoggerTimestampUsesBusinessTimezone(t *testing.T) {
	for _, tc := range []struct {
		name, timezone, instant, want string
	}{
		{"default", "", "2026-01-15T12:34:56.456Z", "2026-01-15 20:34:56.456"},
		{"Shanghai", "Asia/Shanghai", "2026-01-15T12:34:56.456Z", "2026-01-15 20:34:56.456"},
		{"UTC", "UTC", "2026-01-15T12:34:56.456Z", "2026-01-15 12:34:56.456"},
		{"New York winter", "America/New_York", "2026-01-15T12:34:56.456Z", "2026-01-15 07:34:56.456"},
		{"New York summer", "America/New_York", "2026-07-15T12:34:56.456Z", "2026-07-15 08:34:56.456"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			instant, err := time.Parse(time.RFC3339Nano, tc.instant)
			if err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			logger, err := newLogger(&out, platform.Config{BusinessTimezone: tc.timezone})
			if err != nil {
				t.Fatal(err)
			}
			record := slog.NewRecord(instant, slog.LevelError, "automation operation failed", 0)
			record.AddAttrs(slog.String("code", "AUTOMATION_INTERNAL_ERROR"),
				slog.Group("event", slog.Time("time", instant)))
			if err := logger.Handler().Handle(context.Background(), record); err != nil {
				t.Fatal(err)
			}
			want := tc.want + " level=ERROR msg=\"automation operation failed\" code=AUTOMATION_INTERNAL_ERROR event.time=" + tc.instant + "\n"
			if got := out.String(); got != want {
				t.Fatalf("log = %q, want %q", got, want)
			}
			location, _ := (platform.Config{BusinessTimezone: tc.timezone}).BusinessLocation()
			loggedAt, err := time.ParseInLocation("2006-01-02 15:04:05.000", out.String()[:23], location)
			if err != nil || !loggedAt.Equal(instant) {
				t.Fatalf("log changed the instant: %s", out.String())
			}
		})
	}
}

func TestLoggerConcurrentDerivedHandlersKeepRecordsWhole(t *testing.T) {
	var out bytes.Buffer
	logger, err := newLogger(&out, platform.Config{BusinessTimezone: "UTC"})
	if err != nil {
		t.Fatal(err)
	}
	var workers sync.WaitGroup
	for i := range 100 {
		workers.Go(func() { logger.With("worker", i).WithGroup("job").Info("finished", "id", i) })
	}
	workers.Wait()
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 100 {
		t.Fatalf("lost or split concurrent records: %d", len(lines))
	}
	for _, line := range lines {
		if len(line) < 23 {
			t.Fatalf("incomplete timestamp: %s", line)
		}
		if _, err := time.Parse("2006-01-02 15:04:05.000", line[:23]); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(line, " level=INFO msg=finished worker=") || !strings.Contains(line, " job.id=") {
			t.Fatalf("attributes or record boundary corrupted: %s", line)
		}
	}
}

func TestLoggerRejectsInvalidBusinessTimezone(t *testing.T) {
	var out bytes.Buffer
	if _, err := newLogger(&out, platform.Config{BusinessTimezone: "Invalid/Timezone"}); err == nil {
		t.Fatal("invalid timezone accepted")
	}
	if out.Len() != 0 {
		t.Fatal("invalid configuration emitted logs")
	}
}
