// Command kachana runs a private imageboard for a group of friends.
package main

import (
	"context"
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/eingorz/kachana/internal/config"
	"github.com/eingorz/kachana/internal/demo"
	"github.com/eingorz/kachana/internal/i18n"
	"github.com/eingorz/kachana/internal/ops"
	"github.com/eingorz/kachana/internal/store"
	"github.com/eingorz/kachana/internal/web"
)

var version = "dev"

// The licences of Kachana and of everything in the binary, from
// scripts/licenses.sh.
//
//go:embed licenses.txt
var licenses string

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}

func language(getenv func(string) string) string {
	for _, k := range []string{"KACHANA_LANG", "LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := getenv(k); v != "" {
			v, _, _ = strings.Cut(v, "_")
			if l := i18n.Match(v); l != "" {
				return l
			}
			break
		}
	}
	return "en"
}

// listenError explains why a port cannot be used and what to do about it.
func listenError(t func(string, ...any) string, cfg *config.Config, port int, err error) []string {
	other := port + 1
	if port < 1024 || other > 65535 {
		other = config.DefaultPort
	}
	hint := t("cli.port_help", other, cfg.File)
	if cfg.TLS {
		hint = t("cli.tls_ports")
	}
	switch {
	case errors.Is(err, syscall.EADDRINUSE):
		return []string{t("cli.port_busy", port, cfg.Addr), hint}
	case errors.Is(err, syscall.EACCES):
		return []string{t("cli.port_denied", port, cfg.Addr), hint}
	case errors.Is(err, syscall.EADDRNOTAVAIL):
		return []string{t("cli.addr_missing", cfg.Addr, cfg.File)}
	}
	return []string{t("cli.listen_failed", net.JoinHostPort(cfg.Addr, strconv.Itoa(port)), err)}
}

func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	lang := language(getenv)
	t := func(key string, a ...any) string { return i18n.T(lang, key, a...) }
	fail := func(lines ...string) int {
		fmt.Fprintln(stderr, strings.Join(lines, "\n"))
		return 1
	}
	help := func(w io.Writer) {
		fmt.Fprintln(w, t("cli.help", config.FileName))
		for _, k := range config.Keys {
			fmt.Fprintf(w, "  --%-14s %-22s %s\n", k.Name, k.Env, t("cli.opt."+k.Name))
		}
	}

	command := "serve"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		command, args = args[0], args[1:]
	}
	switch command {
	case "serve", "demo":
	case "import":
		return runImport(ctx, lang, args, getenv, stdout, stderr)
	case "config":
		return runConfig(lang, args, getenv, stdout, stderr)
	case "css":
		return runCSS(ctx, lang, args, getenv, stdout, stderr)
	case "health":
		return runHealth(ctx, lang, args, getenv, stdout, stderr)
	case "backup", "verify", "restore", "update":
		return operations(lang, getenv, stdout, stderr).Run(ctx, command, args)
	case "version":
		fmt.Fprintln(stdout, version)
		return 0
	case "licenses":
		fmt.Fprint(stdout, licenses)
		return 0
	case "help":
		help(stdout)
		return 0
	default:
		help(stderr)
		return fail("", t("cli.unknown_command", command))
	}

	cfg, rest, err := config.Load(args, getenv, stderr)
	var bad *config.Error
	switch {
	case errors.Is(err, flag.ErrHelp):
		help(stdout)
		return 0
	case errors.As(err, &bad):
		lines := []string{t("cli.bad_config", bad.Key, bad.Value, bad.Source, t(bad.Reason))}
		if bad.Key == "port" {
			lines = append(lines, t("cli.port_help", config.DefaultPort, config.FileName))
		}
		return fail(lines...)
	case err != nil:
		return fail(err.Error())
	case len(rest) > 0:
		help(stderr)
		return fail("", t("cli.unknown_command", rest[0]))
	}

	// A restore cut short may have moved the config file too, so it is read again.
	if err := ops.Recover(layout(cfg)); err != nil {
		return fail(opsText(lang, err))
	}
	if cfg, _, err = config.Load(args, getenv, stderr); err != nil {
		return fail(err.Error())
	}

	// Take the port first: a second instance must not touch the data.
	ln, err := net.Listen("tcp", cfg.Listen())
	if err != nil {
		return fail(listenError(t, cfg, cfg.Port, err)...)
	}
	defer ln.Close()
	var plain net.Listener // for tls = auto
	if cfg.TLS {
		if plain, err = net.Listen("tcp", net.JoinHostPort(cfg.Addr, strconv.Itoa(config.HTTPPort))); err != nil {
			return fail(listenError(t, cfg, config.HTTPPort, err)...)
		}
		defer plain.Close()
	}

	st, err := store.Open(cfg.DataDir)
	if errors.Is(err, store.ErrTooNew) {
		return fail(t("cli.too_new", cfg.DataDir))
	}
	if err != nil {
		return fail(t("cli.open_failed", cfg.DataDir, err))
	}
	defer st.Close()

	lg := log.New(stdout, "", log.LstdFlags)
	if n, err := st.CleanUploads(ctx); err != nil {
		lg.Print(t("cli.clean_failed", err))
	} else if n > 0 {
		lg.Print(t("cli.cleaned", n))
	}
	if command == "demo" {
		isDemo, err := st.IsDemo(ctx)
		if err != nil {
			return fail(err.Error())
		}
		used, err := st.HasUsers(ctx)
		if err != nil {
			return fail(err.Error())
		}
		if used && !isDemo {
			return fail(t("cli.demo_not_empty", cfg.DataDir))
		}
		if !used {
			lg.Print(t("cli.demo_filling"))
			if err := demo.Fill(ctx, st, lang); err != nil {
				return fail(err.Error())
			}
		}
		now, err := st.Settings(ctx) // the sample may be from an earlier start
		if err != nil {
			return fail(err.Error())
		}
		lg.Print(t("cli.demo_accounts", demo.Password, strings.Join(demo.Accounts(now.Lang), ", ")))
	}

	app, err := web.New(st, cfg, lg)
	if err != nil {
		return fail(err.Error())
	}
	defer app.Close()
	app.ImportCommand = importCommand(cfg)
	app.Release = version
	app.LastBackup = func() (time.Time, int64, error) { return ops.LastBackup(cfg.DataDir) }
	health := ops.HealthHandler(version, st.Ping)
	mux := http.NewServeMux()
	mux.Handle("GET "+ops.HealthPath, health)
	mux.Handle("/", app.Handler())
	srv := &http.Server{
		Handler:           mux,
		ErrorLog:          lg,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       5 * time.Minute, // photos over a slow mobile connection
		WriteTimeout:      5 * time.Minute,
		IdleTimeout:       2 * time.Minute,
	}
	srv.RegisterOnShutdown(app.EndStreams)
	lg.Print(t("cli.running", cfg.PublicURL, cfg.Listen(), cfg.DataDir))
	if u := cfg.Local(); u != nil {
		lg.Print(t("cli.local", u))
	} else if cfg.LocalURL != nil && cfg.Secure() && cfg.LocalURL.Scheme == "http" {
		lg.Print(t("cli.local_http", cfg.LocalURL))
	}
	if ip, err := netip.ParseAddr(cfg.Addr); cfg.URLIsDefault && (err != nil || !ip.IsLoopback()) {
		lg.Print(t("cli.no_url", cfg.PublicURL))
	}
	if u := app.SetupURL(); u != "" {
		lg.Print(t("cli.setup", u))
		if u := app.LocalSetupURL(); u != "" {
			lg.Print(t("cli.setup_local", u))
		}
	}

	served := make(chan error, 2)
	servers := []*http.Server{srv}
	if cfg.TLS {
		certs := newCertificates(cfg, lg, t)
		srv.TLSConfig = certs.TLSConfig()
		door := &http.Server{Handler: certs.HTTPHandler(plainHandler(cfg, health)), ErrorLog: lg,
			ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: time.Minute}
		servers = append(servers, door)
		go func() { served <- door.Serve(plain) }()
		go func() { served <- srv.ServeTLS(ln, "", "") }()
		go certs.obtain()
	} else {
		go func() { served <- srv.Serve(ln) }()
	}
	select {
	case err := <-served:
		return fail(err.Error())
	case <-ctx.Done():
	}
	lg.Print(t("cli.stopping"))
	// Requests in progress get a moment to finish.
	limit, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	for _, s := range servers {
		if err := s.Shutdown(limit); err != nil {
			s.Close()
		}
	}
	lg.Print(t("cli.stopped"))
	return 0
}
