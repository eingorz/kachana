package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/eingorz/kachana/internal/config"
	"github.com/eingorz/kachana/internal/i18n"
	"github.com/eingorz/kachana/internal/ops"
)

// withInstalled makes commands without --data work with the installed server.
func withInstalled(args []string, getenv func(string) string) ([]string, ops.Installation, error) {
	in, err := ops.Installed()
	given := slices.ContainsFunc(args, func(s string) bool {
		name, _, _ := strings.Cut(strings.TrimLeft(s, "-"), "=")
		return strings.HasPrefix(s, "-") && name == "data"
	})
	if err != nil || in.Data == "" || given || getenv("KACHANA_DATA") != "" {
		return args, in, err
	}
	return append([]string{"--data=" + in.Data}, args...), in, nil
}

// runConfig shows the port and the public URL, or changes them in the config
// file: kachana config --port 9000 --url https://ducks.example.com
func runConfig(lang string, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	t := func(key string, a ...any) string { return i18n.T(lang, key, a...) }
	fail := func(lines ...string) int {
		fmt.Fprintln(stderr, strings.Join(lines, "\n"))
		return 1
	}
	badConfig := func(err error) int {
		var bad *config.Error
		if errors.As(err, &bad) {
			return fail(t("cli.bad_config", bad.Key, bad.Value, bad.Source, t(bad.Reason)))
		}
		return fail(opsText(lang, err))
	}
	args, installed, err := withInstalled(args, getenv)
	if err != nil {
		return fail(err.Error())
	}
	fs := flag.NewFlagSet("config", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	data, port, public, local := fs.String("data", getenv("KACHANA_DATA"), ""), fs.String("port", "", ""), fs.String("url", "", ""), fs.String("local-url", "", "")
	if err := fs.Parse(args); errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(stdout, t("cli.config_help"))
		return 0
	} else if err != nil || fs.NArg() > 0 {
		return fail(t("cli.config_help"))
	}
	if *data == "" {
		*data = config.DefaultData
	}
	base := []string{"--data", *data}
	noEnv := func(string) string { return "" }
	// What the file says, without the environment of this terminal.
	now, _, err := config.Load(base, noEnv, io.Discard)
	if err != nil {
		return badConfig(err)
	}
	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	shown := func(c *config.Config) string {
		if u := c.Local(); u != nil {
			return u.String()
		}
		return "–"
	}
	if !given["port"] && !given["url"] && !given["local-url"] {
		fmt.Fprintln(stdout, t("cli.config_now", now.Port, now.Addr, now.PublicURL, shown(now), now.File))
		return 0
	}

	var set []ops.Setting
	next := base
	if given["port"] {
		set = append(set, ops.Setting{Key: "port", Value: *port})
		next = append(next, "--port="+*port)
	}
	// An address like http://192.168.1.5:8080 has to follow the port.
	follow := func(u *url.URL) string {
		if u == nil || u.Port() != strconv.Itoa(now.Port) {
			return ""
		}
		return (&url.URL{Scheme: u.Scheme, Host: net.JoinHostPort(u.Hostname(), *port)}).String()
	}
	if given["port"] && !given["local-url"] {
		if u := follow(now.LocalURL); u != "" {
			*local, given["local-url"] = u, true
		}
	}
	if given["local-url"] {
		*local = strings.TrimRight(*local, "/")
		set = append(set, ops.Setting{Key: "local-url", Value: *local})
		next = append(next, "--local-url="+*local)
	}
	followed := false
	if given["port"] && !given["url"] && !now.URLIsDefault {
		if u := follow(now.PublicURL); u != "" {
			*public, followed = u, true
		}
	}
	if given["url"] || followed {
		*public = strings.TrimRight(*public, "/")
		set = append(set, ops.Setting{Key: "url", Value: *public})
		next = append(next, "--url="+*public)
	}
	cfg, _, err := config.Load(next, noEnv, io.Discard)
	if err != nil {
		return badConfig(err)
	}

	if cfg.Port != now.Port {
		service := installed.Service != "" && filepath.Clean(installed.Data) == filepath.Dir(now.File)
		if service && cfg.Port < 1024 && now.Port >= 1024 && !now.TLS {
			// Only install.sh can give the service the right to such a port.
			return fail(t("cli.config_low_port", cfg.Port))
		}
		if cfg.TLS && cfg.Port == config.HTTPPort {
			return fail(t("cli.tls_ports"))
		}
		ln, err := net.Listen("tcp", cfg.Listen())
		if err != nil {
			return fail(listenError(t, cfg, cfg.Port, err)[0], t("cli.config_unchanged"))
		}
		ln.Close()
	}
	text, err := ops.ConfigText(layout(now))
	if err == nil {
		err = ops.WriteConfig(layout(now), ops.EditConfig(text, set))
	}
	if err != nil {
		if os.IsPermission(err) {
			return fail(err.Error(), t("cli.config_sudo"))
		}
		return fail(opsText(lang, err))
	}

	fmt.Fprintln(stdout, t("cli.config_saved", cfg.Port, cfg.Addr, cfg.PublicURL, shown(cfg), cfg.File))
	for _, k := range config.Keys {
		if given[k.Name] && getenv(k.Env) != "" {
			fmt.Fprintln(stdout, t("cli.config_env", k.Env))
		}
	}
	if cfg.PublicURL.String() != now.PublicURL.String() {
		fmt.Fprintln(stdout, t("cli.config_login"))
	}
	if cfg.Port != now.Port && cfg.PublicURL.Port() != strconv.Itoa(cfg.Port) && !cfg.TLS {
		fmt.Fprintln(stdout, t("cli.config_proxy", cfg.Port))
	}
	if installed.Service != "" && filepath.Clean(installed.Data) == filepath.Dir(now.File) {
		fmt.Fprintln(stdout, t("cli.config_restart_service", installed.Service))
	} else {
		fmt.Fprintln(stdout, t("cli.config_restart"))
	}
	return 0
}
