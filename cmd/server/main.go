package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/mengdebiao/infra-expiry/internal/app"
	"github.com/mengdebiao/infra-expiry/internal/identity"
	"github.com/mengdebiao/infra-expiry/internal/platform"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	cfg, e := platform.FromEnv(version)
	if len(os.Args) == 1 {
		logger := configurationLogger(os.Stdout, cfg)
		slog.SetDefault(logger)
		ctx = platform.WithStartupLogger(ctx, logger)
		if e != nil {
			logStartupFailure(logger, "configuration", e, 0)
		}
	}
	if e == nil {
		e = runWithConfig(ctx, cfg, os.Args[1:], os.Stdout)
	}
	if e != nil {
		if platform.StartupLogger(ctx) == nil {
			fmt.Fprintln(os.Stderr, e)
		}
		os.Exit(1)
	}
}
func runWithConfig(ctx context.Context, cfg platform.Config, args []string, out io.Writer) (runErr error) {
	started := time.Now()
	stage := "configuration"
	var logger *slog.Logger
	if len(args) == 0 {
		logger = platform.StartupLogger(ctx)
		if logger == nil {
			logger = configurationLogger(out, cfg)
		}
		ctx = platform.WithStartupLogger(ctx, logger)
		defer func() {
			if runErr != nil {
				logStartupFailure(logger, stage, runErr, time.Since(started))
			}
		}()
	}
	cfg, e := cfg.Validate()
	if e != nil {
		return e
	}
	if len(args) > 0 {
		switch args[0] {
		case "health":
			if len(args) != 1 {
				return errors.New("health takes no arguments")
			}
			_, port, e := net.SplitHostPort(cfg.Address)
			if e != nil {
				return errors.New("invalid health address")
			}
			ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			req, e := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort("127.0.0.1", port)+"/health/ready", nil)
			if e != nil {
				return e
			}
			client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{Proxy: nil}}
			res, e := client.Do(req)
			if e != nil {
				return errors.New("health check failed")
			}
			defer res.Body.Close()
			if res.StatusCode != http.StatusOK {
				return errors.New("application is not ready")
			}
			_, e = io.WriteString(out, "ready\n")
			return e
		case "status", "backup", "verify-backup", "restore", "storage":
			return runMaintenance(ctx, cfg, args, out)
		case "reset-password":
			if len(args) != 3 || args[1] != "--password-file" {
				return errors.New("usage: server reset-password --password-file /path/to/private-file")
			}
			secret, e := readPrivatePassword(args[2])
			if e != nil {
				return e
			}
			db, closeDB, e := platform.Open(ctx, cfg)
			if e != nil {
				return e
			}
			defer closeDB()
			if e = identity.ResetPassword(ctx, db, secret); e != nil {
				return e
			}
			_, e = io.WriteString(out, "Operator password reset; all sessions revoked.\n")
			return e
		default:
			return errors.New("supported commands: health, status, backup, verify-backup, restore, storage, reset-password")
		}
	}
	stage = "application_init"
	logger.Info("开始启动 InfraExpiry", "version", cfg.Version)
	logger.Info("运行配置确认", "timezone", cfg.BusinessTimezone, "address", cfg.Address, "workers", cfg.JobsWorkers)
	a, e := app.NewWithContext(ctx, cfg)
	if e != nil {
		return e
	}
	defer func() {
		runErr = errors.Join(runErr, a.Close())
		if runErr == nil {
			logger.Info("InfraExpiry 已停止")
		}
	}()
	stage = "http_listen"
	listener, e := net.Listen("tcp", cfg.Address)
	if e != nil {
		return e
	}
	defer listener.Close()
	server := &http.Server{Addr: cfg.Address, Handler: a.Handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 40 * time.Second, IdleTimeout: 60 * time.Second}
	result := make(chan error, 1)
	go func() { result <- server.Serve(listener) }()
	logger.Info("HTTP 服务开始监听", "address", listener.Addr().String())
	logger.Info("InfraExpiry 启动完成", "duration_ms", time.Since(started).Milliseconds())
	stage = "http_serve"
	select {
	case e := <-result:
		if errors.Is(e, http.ErrServerClosed) {
			return nil
		}
		return e
	case <-ctx.Done():
		stage = "shutdown"
		logger.Info("正在停止 InfraExpiry")
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		e := server.Shutdown(shutdown)
		if e != nil {
			server.Close()
		}
		return e
	}
}
func readPrivatePassword(path string) (string, error) {
	f, e := os.Open(path)
	if e != nil {
		return "", e
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil {
		return "", e
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return "", errors.New("password file must be regular and accessible only to its owner (0600 or 0400)")
	}
	raw, e := io.ReadAll(io.LimitReader(f, 131))
	if e != nil {
		return "", e
	}
	password := strings.TrimSuffix(strings.TrimSuffix(string(raw), "\n"), "\r")
	if len(password) < 12 || len(password) > 128 {
		return "", errors.New("password must contain 12..128 bytes")
	}
	return password, nil
}
