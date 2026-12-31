package ops

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

// InstallFile is written by install.sh. It belongs to root, unlike the config
// in the data directory, so the service cannot change where updates come from.
const InstallFile = "/etc/kachana/install.conf"

// Instance is what the server's own configuration says.
type Instance struct {
	Layout
	HealthURL string
	Args      []string // arguments that start the server with this data
}

// App connects the commands to the server.
type App struct {
	Version   string
	MaxSchema int
	// Load resolves the server options in args (such as --data) and returns
	// what is left over.
	Load func(args []string) (Instance, []string, error)

	Lang     string // "cs" or "en"; empty means from the environment
	Out, Err io.Writer
	Health   Health // URL comes from Load

	install string // tests replace InstallFile
}

// Commands lists what Run understands.
var Commands = []string{"backup", "verify", "restore", "update"}

// Run executes one of Commands and returns the exit code.
func (a App) Run(ctx context.Context, command string, args []string) int {
	if a.Lang == "" {
		a.Lang = Lang(os.Getenv)
	}
	if a.Out == nil {
		a.Out = os.Stdout
	}
	if a.Err == nil {
		a.Err = os.Stderr
	}
	if a.install == "" {
		a.install = InstallFile
	}
	// SIGHUP too: a lost SSH session must not stop an update half way.
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	err := a.run(ctx, command, args)
	switch {
	case err == nil:
		return 0
	case errors.Is(err, flag.ErrHelp):
		fmt.Fprintln(a.Out, a.t("help."+command)+"\n"+a.t("help.common"))
		return 0
	}
	fmt.Fprintln(a.Err, explain(a.Lang, err))
	if e, ok := err.(*Error); ok && e.Key == "err.usage" {
		fmt.Fprintln(a.Err, a.t("help."+command))
		return 2
	}
	return 1
}

func (a App) t(key string, args ...any) string { return text(a.Lang, key, args...) }

func (a App) say(key string, args ...any) { fmt.Fprintln(a.Out, a.t(key, args...)) }

func (a App) usage(key string, args ...any) error {
	return &Error{Key: "err.usage", Args: []any{a.t(key, args...)}}
}

// Options of each command; true means it takes a value.
var options = map[string]map[string]bool{
	"backup":  {"output": true},
	"verify":  {},
	"restore": {"keep-config": false},
	"update":  {"release-url": true, "allow-http": false, "force": false, "check": false},
}

// split takes the command's own options out of args. The rest belongs to the
// server configuration.
func (a App) split(command string, args []string) (own map[string]string, rest []string, err error) {
	own = map[string]string{}
	for i := 0; i < len(args); i++ {
		s := args[i]
		if s == "--" {
			return own, append(rest, args[i:]...), nil
		}
		name, val, hasVal := strings.Cut(strings.TrimLeft(s, "-"), "=")
		takes, known := options[command][name]
		switch {
		case !strings.HasPrefix(s, "-"):
			rest = append(rest, s)
		case name == "h" || name == "help":
			return nil, nil, flag.ErrHelp
		case !known:
			rest = append(rest, s)
		case !takes:
			own[name] = "1"
		case hasVal:
			own[name] = val
		case i+1 < len(args):
			i++
			own[name] = args[i]
		default:
			return nil, nil, a.usage("usage.missing", s)
		}
	}
	return own, rest, nil
}

func (a App) run(ctx context.Context, command string, args []string) error {
	if _, ok := options[command]; !ok {
		return a.usage("usage.extra", command)
	}
	own, rest, err := a.split(command, args)
	if err != nil {
		return err
	}
	inst, err := readInstall(a.install)
	if err != nil {
		return err
	}
	// On an installed server "kachana backup" means that server.
	picks := func(s string) bool {
		name, _, _ := strings.Cut(strings.TrimLeft(s, "-"), "=")
		return strings.HasPrefix(s, "-") && name == "data"
	}
	if inst["data"] != "" && os.Getenv("KACHANA_DATA") == "" && !slices.ContainsFunc(rest, picks) {
		rest = append([]string{"--data=" + inst["data"]}, rest...)
	}
	in, files, err := a.Load(rest)
	if err != nil {
		return err
	}
	if in.Layout, err = in.Layout.normal(); err != nil {
		return err
	}
	if command == "verify" || command == "restore" {
		if len(files) != 1 {
			return a.usage("usage.file")
		}
	} else if len(files) > 0 {
		return a.usage("usage.extra", files[0])
	}

	var svc Service
	if _, err := os.Stat("/run/systemd/system"); err == nil &&
		inst["service"] != "" && filepath.Clean(inst["data"]) == filepath.Dir(in.Config) {
		svc = Systemd{inst["service"]}
	}
	health := a.Health
	health.URL = in.HealthURL

	switch command {
	case "backup":
		r, err := Backup(ctx, in.Layout, BackupOptions{Output: own["output"], Version: a.Version})
		if err != nil {
			return err
		}
		a.say("ok.backup", r.Path, size(r.Size), len(r.Manifest.Files))
		if len(r.Skipped) > 0 {
			a.say("ok.skipped", strings.Join(r.Skipped, ", "))
		}
	case "verify":
		m, err := Verify(ctx, in.Layout, files[0])
		if err != nil {
			return err
		}
		a.say("ok.verify", m.Version, m.Created.Local().Format(time.DateTime), len(m.Files))
	case "restore":
		if err := needRoot(svc); err != nil {
			return err
		}
		_, keep := own["keep-config"]
		r, err := Restore(ctx, in.Layout, RestoreOptions{Archive: files[0], KeepConfig: keep, MaxSchema: a.MaxSchema, Service: svc, Health: health})
		if err != nil {
			return err
		}
		a.say("ok.restore", r.Manifest.Created.Local().Format(time.DateTime))
		if r.Aside != "" {
			a.say("ok.aside", r.Aside)
		}
		a.sayStopped(ctx, svc)
	case "update":
		if err := needRoot(svc); err != nil {
			return err
		}
		bin, err := os.Executable()
		if err != nil {
			return err
		}
		if bin, err = filepath.EvalSymlinks(bin); err != nil {
			return err
		}
		run := svc
		if svc == nil {
			uid, gid := owner(in.DataDir)
			run = &Process{Path: bin, Args: in.Args, UID: uid, GID: gid}
		}
		o := UpdateOptions{
			Binary: bin, Current: a.Version, Service: run, Health: health,
			Step: func(key string, args ...any) { a.say(key, args...) },
		}
		for _, v := range []string{own["release-url"], os.Getenv("KACHANA_RELEASE_URL"), inst["release_url"]} {
			if o.ReleaseURL == "" {
				o.ReleaseURL = v
			}
		}
		_, o.AllowHTTP = own["allow-http"]
		_, o.Force = own["force"]
		_, o.CheckOnly = own["check"]
		r, err := Update(ctx, in.Layout, o)
		if err != nil {
			return err
		}
		switch {
		case r.Updated:
			a.say("ok.update", r.From, r.To, r.Backup)
			a.sayStopped(ctx, svc)
		case newer(r.To, r.From):
			a.say("ok.available", r.To, r.From)
		default:
			a.say("ok.current", r.From)
		}
	}
	return nil
}

func (a App) sayStopped(ctx context.Context, svc Service) {
	if svc != nil {
		if on, err := svc.Active(ctx); on || err != nil {
			return
		}
	}
	a.say("ok.start")
}

func needRoot(svc Service) error {
	if svc != nil && os.Geteuid() != 0 {
		return &Error{Key: "err.sudo"}
	}
	return nil
}

func owner(dir string) (uid, gid int) {
	if fi, err := os.Stat(dir); err == nil {
		if st, ok := fi.Sys().(*syscall.Stat_t); ok {
			return int(st.Uid), int(st.Gid)
		}
	}
	return -1, -1
}

// readInstall reads key=value lines. A missing file means no installation.
func readInstall(file string) (map[string]string, error) {
	b, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for line := range strings.Lines(string(b)) {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok && !strings.HasPrefix(k, "#") {
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return out, nil
}

func size(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%.1f kB", float64(n)/(1<<10))
}
