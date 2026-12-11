package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mengdebiao/infra-expiry/internal/platform"
)

type lifecycleOutput struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (o *lifecycleOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buffer.Write(p)
}

func (o *lifecycleOutput) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buffer.String()
}

func TestServerLogsListeningAddressAndGracefulStop(t *testing.T) {
	for _, timezone := range []string{"", "UTC", "America/New_York"} {
		t.Run("timezone="+timezone, func(t *testing.T) {
			testServerLogsListeningAddressAndGracefulStop(t, timezone)
		})
	}
}

func testServerLogsListeningAddressAndGracefulStop(t *testing.T, timezone string) {
	cfg := platform.Config{DataDir: t.TempDir(), Address: "127.0.0.1:0", Version: "0.1.0",
		OperatorUsername: "fixture-owner", OperatorPassword: "fixture-only-password-123",
		PublicOrigin: "https://expiry.example.com", BusinessTimezone: timezone}
	captureServerLifecycle(t, cfg)
}

func captureServerLifecycle(t *testing.T, cfg platform.Config) string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var out lifecycleOutput
	result := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		result <- runWithConfig(ctx, cfg, nil, &out)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("server did not stop")
		}
	})

	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	var address string
	for address == "" || !strings.Contains(out.String(), `msg="InfraExpiry 启动完成"`) {
		select {
		case <-deadline.C:
			t.Fatalf("no listening log: %s", out.String())
		case <-ticker.C:
			for _, line := range strings.Split(out.String(), "\n") {
				if strings.Contains(line, `msg="HTTP 服务开始监听"`) {
					match := regexp.MustCompile(`address=(\S+)`).FindStringSubmatch(line)
					if len(match) == 2 {
						address = match[1]
					}
				}
			}
		}
	}
	startupLines := strings.Count(out.String(), "\n")
	client := &http.Client{Timeout: 3 * time.Second}
	for range 3 {
		res, err := client.Get("http://" + address + "/health/ready")
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("listening log emitted before application was ready: %d", res.StatusCode)
		}
	}
	if lines := strings.Count(out.String(), "\n"); lines != startupLines {
		t.Fatalf("health requests added noise to startup logs: %s", out.String())
	}
	cancel()
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("graceful stop timed out")
	}
	logs := out.String()
	location, err := cfg.BusinessLocation()
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(logs), "\n") {
		if len(line) < 23 {
			t.Fatalf("incomplete timestamp: %s", line)
		}
		_, err := time.ParseInLocation(logTimeLayout, line[:23], location)
		if err != nil {
			t.Fatalf("invalid log timestamp: %s", line)
		}
	}
	previous := -1
	for _, message := range []string{"开始启动 InfraExpiry", "HTTP 服务开始监听", "InfraExpiry 启动完成", "正在停止 InfraExpiry", "InfraExpiry 已停止"} {
		position := strings.Index(logs, `msg="`+message+`"`)
		if position <= previous || strings.Count(logs, `msg="`+message+`"`) != 1 {
			t.Fatalf("missing, repeated or unordered lifecycle log %q: %s", message, logs)
		}
		previous = position
	}
	if !strings.Contains(logs, "version="+cfg.Version) {
		t.Fatalf("startup version missing: %s", logs)
	}
	for _, private := range []string{cfg.OperatorUsername, cfg.OperatorPassword, cfg.PublicOrigin, cfg.DataDir} {
		if strings.Contains(logs, private) {
			t.Fatal("private configuration exposed in lifecycle logs")
		}
	}
	return logs
}

func TestFailedStartupNeverLogsListeningOrSuccessfulStop(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	for _, failure := range []string{"occupied address", "invalid data directory"} {
		t.Run(failure, func(t *testing.T) {
			cfg := platform.Config{DataDir: t.TempDir(), Address: listener.Addr().String(),
				OperatorUsername: "fixture-owner", OperatorPassword: "fixture-only-password-123"}
			if failure == "invalid data directory" {
				cfg.DataDir = "/dev/null/not-a-directory"
			}
			var out bytes.Buffer
			if err := runWithConfig(context.Background(), cfg, nil, &out); err == nil {
				t.Fatal("startup should have failed")
			}
			if !strings.Contains(out.String(), `msg="开始启动 InfraExpiry"`) {
				t.Fatalf("startup attempt missing: %s", out.String())
			}
			if strings.Contains(out.String(), "HTTP 服务开始监听") || strings.Contains(out.String(), "InfraExpiry 已停止") {
				t.Fatalf("failed startup logged success: %s", out.String())
			}
			if strings.Count(out.String(), `msg=启动失败 `) != 1 {
				t.Fatalf("failure must have one diagnostic record: %s", out.String())
			}
		})
	}
}
