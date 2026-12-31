package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/eingorz/kachana/internal/config"
	"github.com/eingorz/kachana/internal/i18n"
	"github.com/eingorz/kachana/internal/ops"
	"github.com/eingorz/kachana/internal/store"
)

// runCSS turns the admin's stylesheet off when it made the site unusable:
// kachana css off
func runCSS(ctx context.Context, lang string, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	t := func(key string, a ...any) string { return i18n.T(lang, key, a...) }
	fail := func(line string) int {
		fmt.Fprintln(stderr, line)
		return 1
	}
	if slices.ContainsFunc(args, func(s string) bool { return s == "-h" || s == "-help" || s == "--help" }) {
		fmt.Fprintln(stdout, t("cli.css_help"))
		return 0
	}
	// "on" and "off" may come before the options or after them.
	want := ""
	if i := slices.IndexFunc(args, func(s string) bool { return s == "on" || s == "off" }); i >= 0 {
		want, args = args[i], slices.Delete(slices.Clone(args), i, i+1)
	}
	args, _, err := withInstalled(args, getenv)
	if err != nil {
		return fail(err.Error())
	}
	cfg, rest, err := config.Load(args, getenv, io.Discard)
	var bad *config.Error
	switch {
	case errors.As(err, &bad):
		return fail(t("cli.bad_config", bad.Key, bad.Value, bad.Source, t(bad.Reason)))
	case err != nil || len(rest) > 0:
		return fail(t("cli.css_help"))
	}
	if _, err := os.Stat(filepath.Join(cfg.DataDir, store.DatabaseName)); err != nil {
		if os.IsPermission(err) {
			return fail(err.Error() + "\n" + t("cli.config_sudo"))
		}
		return fail(t("cli.no_instance", cfg.DataDir))
	}
	if owner, ok := foreignOwner(cfg.DataDir); ok {
		return fail(t("cli.owner", cfg.DataDir, owner, strings.TrimSpace("sudo -u "+owner+" kachana css "+want+" --data "+quote(filepath.Dir(cfg.File)))))
	}
	st, err := store.Open(cfg.DataDir)
	if errors.Is(err, store.ErrTooNew) {
		return fail(t("cli.too_new", cfg.DataDir))
	}
	if err != nil {
		return fail(t("cli.open_failed", cfg.DataDir, err))
	}
	defer st.Close()
	if want != "" {
		if err := st.SetCSSOff(ctx, want == "off"); err != nil {
			return fail(err.Error())
		}
	}
	now, err := st.Settings(ctx)
	switch {
	case err != nil:
		return fail(err.Error())
	case !now.Brand.CSS.Set():
		fmt.Fprintln(stdout, t("cli.css_gone"))
	case now.CSSOff:
		fmt.Fprintln(stdout, t("cli.css_off"))
	default:
		fmt.Fprintln(stdout, t("cli.css_on"))
	}
	return 0
}

// runHealth asks the running server whether it works. The Docker image has no
// other program that could.
func runHealth(ctx context.Context, lang string, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	args, _, err := withInstalled(args, getenv)
	var cfg *config.Config
	if err == nil {
		cfg, _, err = config.Load(args, getenv, io.Discard)
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	url := ops.HealthURL(cfg.Addr, cfg.HealthPort())
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{}} // no proxy from the environment
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err == nil {
		var r *http.Response
		if r, err = client.Do(req); err == nil {
			r.Body.Close()
			if r.StatusCode != http.StatusOK {
				err = errors.New(r.Status)
			}
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, i18n.T(lang, "cli.health_bad", url, err))
		return 1
	}
	fmt.Fprintln(stdout, "ok")
	return 0
}

func quote(s string) string {
	if s != "" && !strings.ContainsFunc(s, func(r rune) bool {
		return !strings.ContainsRune("/._-+:,@%=", r) && (r < '0' || r > '9') && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z')
	}) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// importCommand is what brings a dump of BORD into this instance, ready to be
// copied. The setup shows it.
func importCommand(cfg *config.Config) string {
	const files = " dump.sql --uploads uploads"
	exe, err := os.Executable()
	if err != nil {
		exe = "kachana"
	}
	if in, err := ops.Installed(); err == nil && in.Data != "" && filepath.Clean(in.Data) == filepath.Dir(cfg.File) {
		if u, err := user.Current(); err == nil && u.Uid != "0" {
			return "sudo -u " + u.Username + " kachana import" + files
		}
		return "sudo kachana import" + files
	}
	// The Docker image has no shell, so the import runs in a container next to
	// this one, over the same volume.
	if id := os.Getenv("HOSTNAME"); os.Getenv("KACHANA_IMAGE") != "" && id != "" {
		return `docker run --rm --volumes-from ` + quote(id) + ` -v "$PWD:/bord:ro" "$(docker inspect -f '{{.Config.Image}}' ` + quote(id) + `)" import /bord/dump.sql --uploads /bord/uploads`
	}
	return quote(exe) + " import --data " + quote(filepath.Dir(cfg.File)) + files
}
