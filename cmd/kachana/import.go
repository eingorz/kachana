package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/eingorz/kachana/internal/bordimport"
	"github.com/eingorz/kachana/internal/config"
	"github.com/eingorz/kachana/internal/i18n"
	"github.com/eingorz/kachana/internal/ops"
	"github.com/eingorz/kachana/internal/store"
)

type importArgs struct {
	dumps []string
	opt   bordimport.Options
	rest  []string // for config.Load
}

// parseImport takes the options in any order, before the file and after it.
func parseImport(args []string, t func(string, ...any) string) (importArgs, error) {
	a := importArgs{opt: bordimport.Options{Rename: map[string]string{}, Link: map[string]string{}}}
	for i := 0; i < len(args); i++ {
		if !strings.HasPrefix(args[i], "-") {
			a.dumps = append(a.dumps, args[i])
			continue
		}
		name, value, has := strings.Cut(strings.TrimLeft(args[i], "-"), "=")
		next := func() error {
			if has {
				return nil
			}
			if i++; i >= len(args) {
				return errors.New(t("cli.import_value", "--"+name))
			}
			value = args[i]
			return nil
		}
		switch name {
		case "dry-run":
			if has {
				return a, errors.New(t("cli.import_dry"))
			}
			a.opt.DryRun = true
		case "uploads":
			if err := next(); err != nil {
				return a, err
			}
			if a.opt.Uploads = value; value == "" {
				return a, errors.New(t("cli.import_value", "--uploads"))
			}
		case "rename", "link":
			if err := next(); err != nil {
				return a, err
			}
			m := map[string]map[string]string{"rename": a.opt.Rename, "link": a.opt.Link}[name]
			from, to, ok := strings.Cut(value, "=")
			if _, twice := m[from]; !ok || from == "" || to == "" || twice {
				return a, errors.New(t("cli.import_pair", "--"+name, value))
			}
			m[from] = to
		default:
			a.rest = append(a.rest, args[i])
			if !has && slices.ContainsFunc(config.Keys, func(k struct{ Name, Env string }) bool { return k.Name == name }) {
				if err := next(); err != nil {
					return a, err
				}
				a.rest = append(a.rest, value)
			}
		}
	}
	if len(a.dumps) != 1 {
		return a, errors.New(t("cli.import_one"))
	}
	return a, nil
}

func runImport(ctx context.Context, lang string, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	t := func(key string, a ...any) string { return i18n.T(lang, key, a...) }
	fail := func(line string) int {
		fmt.Fprintln(stderr, line)
		return 1
	}
	if slices.ContainsFunc(args, func(s string) bool { return s == "-h" || s == "-help" || s == "--help" }) {
		fmt.Fprintln(stdout, t("cli.import_help"))
		return 0
	}
	a, err := parseImport(args, t)
	if err != nil {
		return fail(err.Error() + "\n\n" + t("cli.import_help"))
	}
	if a.rest, _, err = withInstalled(a.rest, getenv); err != nil {
		return fail(err.Error())
	}
	cfg, _, err := config.Load(a.rest, getenv, stderr)
	var bad *config.Error
	switch {
	case errors.Is(err, flag.ErrHelp):
		return 0
	case errors.As(err, &bad):
		return fail(t("cli.bad_config", bad.Key, bad.Value, bad.Source, t(bad.Reason)))
	case err != nil:
		return fail(err.Error())
	}
	a.opt.Lang = lang
	if owner, ok := foreignOwner(cfg.DataDir); ok {
		return fail(t("cli.import_owner", cfg.DataDir, owner, owner, cfg.DataDir))
	}
	if err := ops.Recover(layout(cfg)); err != nil {
		return fail(opsText(lang, err))
	}

	dump, err := os.Open(a.dumps[0])
	if err != nil {
		return fail(t("cli.import_open", a.dumps[0], err))
	}
	defer dump.Close()

	// A dry run must not create an instance just to look into it.
	var target bordimport.Target
	if _, err := os.Stat(filepath.Join(cfg.DataDir, store.DatabaseName)); err == nil {
		st, err := store.Open(cfg.DataDir)
		if errors.Is(err, store.ErrTooNew) {
			return fail(t("cli.too_new", cfg.DataDir))
		}
		if err != nil {
			return fail(t("cli.open_failed", cfg.DataDir, err))
		}
		defer st.Close()
		ready, err := st.HasUsers(ctx)
		if err != nil {
			return fail(err.Error())
		}
		if ready {
			target = st.Import()
		}
	}
	if target == nil && !a.opt.DryRun {
		// Imported accounts have no password, so nobody could ever log in.
		return fail(t("cli.import_no_admin", cfg.DataDir))
	}

	sum, err := bordimport.Run(ctx, dump, target, a.opt)
	if sum != nil {
		fmt.Fprint(stdout, sum.Text(lang))
	}
	if err != nil {
		fmt.Fprintln(stderr)
		return fail(bordimport.Message(err, lang))
	}
	if sum.Blocked() {
		return 1
	}
	return 0
}
