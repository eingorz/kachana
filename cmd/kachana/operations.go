package main

import (
	"errors"
	"io"
	"os"
	"os/user"
	"strconv"
	"syscall"

	"github.com/eingorz/kachana/internal/config"
	"github.com/eingorz/kachana/internal/i18n"
	"github.com/eingorz/kachana/internal/ops"
	"github.com/eingorz/kachana/internal/store"
)

func layout(cfg *config.Config) ops.Layout {
	return ops.Layout{DataDir: cfg.DataDir, Config: cfg.File, Dirs: append([]string{certsDir}, store.Dirs...)}
}

// operations connects backup, verify, restore and update to the server.
func operations(lang string, getenv func(string) string, stdout, stderr io.Writer) ops.App {
	return ops.App{
		Version: version, MaxSchema: store.SchemaVersion(), Lang: lang, Out: stdout, Err: stderr,
		Load: func(args []string) (ops.Instance, []string, error) {
			cfg, rest, err := config.Load(args, getenv, io.Discard)
			var bad *config.Error
			if errors.As(err, &bad) {
				err = errors.New(i18n.T(lang, "cli.bad_config", bad.Key, bad.Value, bad.Source, i18n.T(lang, bad.Reason)))
			}
			if err != nil {
				return ops.Instance{}, nil, err
			}
			return ops.Instance{
				Layout:    layout(cfg),
				HealthURL: ops.HealthURL(cfg.Addr, cfg.HealthPort()),
				Args:      args[:len(args)-len(rest)],
			}, rest, nil
		},
	}
}

func opsText(lang string, err error) string {
	var e *ops.Error
	if errors.As(err, &e) {
		return e.Text(lang)
	}
	return err.Error()
}

// foreignOwner tells when root works with data of the service user. Files it
// creates would be unreadable for the server.
func foreignOwner(dir string) (string, bool) {
	fi, err := os.Stat(dir)
	if err != nil || os.Geteuid() != 0 {
		return "", false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st.Uid == 0 {
		return "", false
	}
	uid := strconv.FormatUint(uint64(st.Uid), 10)
	if u, err := user.LookupId(uid); err == nil {
		return u.Username, true
	}
	return "#" + uid, true
}
