package main

import (
	"io"
	"log/slog"

	"github.com/mengdebiao/infra-expiry/internal/platform"
)

func newLogger(out io.Writer, cfg platform.Config) (*slog.Logger, error) {
	location, err := cfg.BusinessLocation()
	if err != nil {
		return nil, err
	}
	return slog.New(slog.NewTextHandler(out, &slog.HandlerOptions{
		ReplaceAttr: func(groups []string, attr slog.Attr) slog.Attr {
			if len(groups) == 0 && attr.Key == slog.TimeKey && attr.Value.Kind() == slog.KindTime {
				return slog.Time(attr.Key, attr.Value.Time().In(location))
			}
			return attr
		},
	})), nil
}
