package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"github.com/mengdebiao/infra-expiry/internal/platform"
	"io"
)

func runMaintenance(ctx context.Context, cfg platform.Config, args []string, out io.Writer) error {
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var output, archive string
	keep := 14
	switch args[0] {
	case "backup":
		flags.StringVar(&output, "output-dir", "", "private backup directory")
		flags.IntVar(&keep, "keep", 14, "number of backups to retain; 0 disables retention")
	case "verify-backup", "restore":
		flags.StringVar(&archive, "archive", "", "complete backup archive")
	}
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected maintenance arguments")
	}
	var result any
	var err error
	switch args[0] {
	case "status":
		result, err = platform.Maintenance(ctx, cfg, "status")
	case "backup":
		result, err = platform.Backup(ctx, cfg, output, keep)
	case "verify-backup":
		if archive == "" {
			return errors.New("usage: verify-backup --archive /path/to/backup.tar.gz")
		}
		result, err = platform.VerifyBackup(ctx, archive)
	case "restore":
		if archive == "" {
			return errors.New("usage: restore --archive /path/to/backup.tar.gz (DATA_DIR must be empty)")
		}
		result, err = platform.Restore(ctx, cfg, archive)
	case "storage":
		result, err = platform.Storage(cfg.DataDir)
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(result)
}
