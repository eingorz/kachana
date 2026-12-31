// Command testapp stands in for Kachana in the tests of the installer and of
// backup, restore and update. It follows the contract in the ops package: same
// options, config file, data directory and health endpoint, but it only stores
// notes. Never ship it.
package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/eingorz/kachana/internal/ops"
)

// Set with -ldflags "-X main.version=... -X main.broken=...".
var (
	version = "0.0.1"
	broken  = "" // "crash" damages the data and exits, "sick" never gets healthy
)

type config struct {
	addr, port, data, tls string
}

func load(args []string) (config, []string, error) {
	c := config{addr: "127.0.0.1", port: "8080", data: "kachana-data"}
	fs := flag.NewFlagSet("testapp", flag.ContinueOnError)
	vals := map[string]*string{}
	for _, k := range []string{"addr", "port", "data", "url", "trusted-proxy", "tls"} {
		env := "KACHANA_" + strings.ToUpper(strings.ReplaceAll(k, "-", "_"))
		vals[k] = fs.String(k, os.Getenv(env), "")
	}
	if err := fs.Parse(args); err != nil {
		return c, nil, err
	}
	if *vals["data"] != "" {
		c.data = *vals["data"]
	}
	b, err := os.ReadFile(filepath.Join(c.data, "kachana.conf"))
	if err != nil && !os.IsNotExist(err) {
		return c, nil, err
	}
	for line := range strings.Lines(string(b)) {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		k, v, _ := strings.Cut(line, "=")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		p := vals[k]
		if p == nil {
			return c, nil, fmt.Errorf("unknown setting %q", k)
		}
		if *p == "" {
			*p = v
		}
	}
	for k, p := range map[string]*string{"addr": &c.addr, "port": &c.port, "tls": &c.tls} {
		if *vals[k] != "" {
			*p = *vals[k]
		}
	}
	return c, fs.Args(), nil
}

func (c config) health() string {
	port, _ := strconv.Atoi(c.port)
	if c.tls == "auto" {
		port = 80
	}
	return ops.HealthURL(c.addr, port)
}

func main() {
	log.SetFlags(0)
	args := os.Args[1:]
	if len(args) > 0 && args[0] == "version" {
		fmt.Println("kachana", version)
		return
	}
	if len(args) > 0 && slices.Contains(ops.Commands, args[0]) {
		app := ops.App{Version: version, Load: func(args []string) (ops.Instance, []string, error) {
			c, rest, err := load(args)
			return ops.Instance{Layout: ops.Layout{DataDir: c.data}, HealthURL: c.health(), Args: []string{"--data", c.data}}, rest, err
		}}
		if v := os.Getenv("TESTAPP_HEALTH_TIMEOUT"); v != "" {
			app.Health.Timeout, _ = time.ParseDuration(v)
		}
		os.Exit(app.Run(context.Background(), args[0], args[1:]))
	}
	c, _, err := load(args)
	if err == nil {
		err = serve(c)
	}
	if err != nil {
		log.Fatal(err)
	}
}

func serve(c config) error {
	if err := ops.Recover(ops.Layout{DataDir: c.data}); err != nil && !os.IsNotExist(err) {
		return err
	}
	uploads := filepath.Join(c.data, "uploads")
	if err := os.MkdirAll(uploads, 0o700); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(c.data, "kachana.db")+
		"?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_txlock=immediate")
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE IF NOT EXISTS notes (id INTEGER PRIMARY KEY, file TEXT NOT NULL)"); err != nil {
		return err
	}
	if broken == "crash" {
		db.Exec("DELETE FROM notes; PRAGMA user_version = 99")
		os.RemoveAll(uploads)
		return fmt.Errorf("broken release %s", version)
	}

	mux := http.NewServeMux()
	mux.Handle("GET "+ops.HealthPath, ops.HealthHandler(version, func(ctx context.Context) error {
		if broken == "sick" {
			return fmt.Errorf("sick")
		}
		return db.PingContext(ctx)
	}))
	// Adds a note with a file whose name is its checksum.
	mux.HandleFunc("POST /note", func(w http.ResponseWriter, r *http.Request) {
		b := make([]byte, 4096)
		rand.Read(b)
		sum := sha256.Sum256(b)
		name := hex.EncodeToString(sum[:])
		err := os.WriteFile(filepath.Join(uploads, name), b, 0o600)
		if err == nil {
			_, err = db.Exec("INSERT INTO notes (file) VALUES (?)", name)
		}
		if err != nil {
			http.Error(w, err.Error(), 500)
		}
	})
	// Prints "count checksum" and fails when a file is missing or damaged.
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		rows, err := db.Query("SELECT file FROM notes ORDER BY id")
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		defer rows.Close()
		n, all := 0, sha256.New()
		for rows.Next() {
			var name string
			rows.Scan(&name)
			b, _ := os.ReadFile(filepath.Join(uploads, name))
			if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) != name {
				http.Error(w, "bad file "+name, 500)
				return
			}
			n++
			fmt.Fprintln(all, name)
		}
		fmt.Fprintf(w, "%d %x\n", n, all.Sum(nil))
	})

	ports := []string{c.port}
	if c.tls == "auto" { // no real certificates here, only both ports
		ports = append(ports, "80")
	}
	srv := &http.Server{Handler: mux}
	for _, p := range ports {
		l, err := net.Listen("tcp", net.JoinHostPort(c.addr, p))
		if err != nil {
			return err
		}
		go srv.Serve(l)
	}
	log.Printf("Create the admin account: http://localhost:%s/setup?code=example", c.port)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()
	return srv.Shutdown(context.Background())
}
