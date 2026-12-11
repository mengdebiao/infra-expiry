package main

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/mengdebiao/infra-expiry/internal/platform"
	"github.com/pressly/goose/v3"
	"modernc.org/sqlite"
)

func logStartupFailure(logger *slog.Logger, stage string, err error, elapsed time.Duration) {
	var failure *platform.StartupError
	if errors.As(err, &failure) {
		stage = failure.Stage
	}
	attrs := []any{"stage", stage, "duration_ms", elapsed.Milliseconds()}
	message := err.Error()
	var pathError *os.PathError
	if errors.As(err, &pathError) {
		message = pathError.Err.Error()
	}
	if stage == "database_migration" {
		// Driver errors may contain SQL or asset values. Keep the failed file and
		// error class available without echoing that content to container logs.
		message = "数据库迁移准备或执行失败"
		var partial *goose.PartialError
		if errors.As(err, &partial) && partial.Failed != nil && partial.Failed.Source != nil {
			message = "数据库迁移执行失败"
			attrs = append(attrs, "migration", filepath.Base(partial.Failed.Source.Path), "version", partial.Failed.Source.Version)
		}
		var databaseError *sqlite.Error
		if errors.As(err, &databaseError) {
			attrs = append(attrs, "sqlite_code", databaseError.Code())
		}
	}
	event := "启动失败"
	if stage == "shutdown" {
		event = "InfraExpiry 停止失败"
	}
	if stage == "http_serve" {
		event = "HTTP 服务异常"
	}
	logger.Error(event, append(attrs, "error", message)...)
}
