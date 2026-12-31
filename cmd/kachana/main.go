// Command kachana runs a private imageboard for a group of friends.
package main

import (
	"context"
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
	"strings"
	"syscall"
	"time"

	"github.com/eingorz/kachana/internal/config"
	"github.com/eingorz/kachana/internal/demo"
	"github.com/eingorz/kachana/internal/i18n"
	"github.com/eingorz/kachana/internal/store"
	"github.com/eingorz/kachana/internal/web"
)

var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}

func language(getenv func(string) string) string {
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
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
	case "version":
		fmt.Fprintln(stdout, version)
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

	// Take the port first: a second instance must not touch the data.
	ln, err := net.Listen("tcp", cfg.Listen())
	if err != nil {
		other := cfg.Port + 1
		if cfg.Port < 1024 {
			other = config.DefaultPort
		} else if other > 65535 {
			other = config.DefaultPort
		}
		switch {
		case errors.Is(err, syscall.EADDRINUSE):
			return fail(t("cli.port_busy", cfg.Port, cfg.Addr), t("cli.port_help", other, cfg.File))
		case errors.Is(err, syscall.EACCES):
			return fail(t("cli.port_denied", cfg.Port, cfg.Addr), t("cli.port_help", other, cfg.File))
		case errors.Is(err, syscall.EADDRNOTAVAIL):
			return fail(t("cli.addr_missing", cfg.Addr, cfg.File))
		}
		return fail(t("cli.listen_failed", cfg.Listen(), err))
	}
	defer ln.Close()

	st, err := store.Open(cfg.DataDir)
	if errors.Is(err, store.ErrTooNew) {
		return fail(t("cli.too_new", cfg.DataDir))
	}
	if err != nil {
		return fail(t("cli.open_failed", cfg.DataDir, err))
	}
	defer st.Close()

	lg := log.New(stdout, "", log.LstdFlags)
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
			if err := demo.Fill(ctx, st); err != nil {
				return fail(err.Error())
			}
		}
		lg.Print(t("cli.demo_accounts", demo.Password, strings.Join(demo.Accounts(), ", ")))
	}

	app, err := web.New(st, cfg, lg)
	if err != nil {
		return fail(err.Error())
	}
	defer app.Close()
	srv := &http.Server{
		Handler:           app.Handler(),
		ErrorLog:          lg,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       5 * time.Minute, // photos over a slow mobile connection
		WriteTimeout:      5 * time.Minute,
		IdleTimeout:       2 * time.Minute,
	}
	srv.RegisterOnShutdown(app.EndStreams)
	lg.Print(t("cli.running", cfg.PublicURL, cfg.Listen(), cfg.DataDir))
	if ip, err := netip.ParseAddr(cfg.Addr); cfg.URLIsDefault && (err != nil || !ip.IsLoopback()) {
		lg.Print(t("cli.no_url", cfg.PublicURL))
	}
	if u := app.SetupURL(); u != "" {
		lg.Print(t("cli.setup", u))
	}

	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	select {
	case err := <-served:
		return fail(err.Error())
	case <-ctx.Done():
	}
	lg.Print(t("cli.stopping"))
	// Requests in progress get a moment to finish.
	limit, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := srv.Shutdown(limit); err != nil {
		srv.Close()
	}
	lg.Print(t("cli.stopped"))
	return 0
}
