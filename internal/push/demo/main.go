// Command demo shows the PWA part of package push without the rest of
// Kachana: go run ./internal/push/demo
package main

import (
	"context"
	"flag"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/eingorz/kachana/internal/push"
	"github.com/eingorz/kachana/internal/push/pushtest"
)

const (
	user    = 1
	session = "demo"
	csrf    = "demo"
	csp     = "default-src 'none'; img-src 'self'; style-src 'self'; script-src 'self'; connect-src 'self'; " +
		"manifest-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"
)

var page = template.Must(template.New("").Parse(`<!doctype html>
<html lang="{{.In.Lang}}" data-theme="{{.In.Theme}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.In.Name}}</title>{{.Head}}</head><body>
<h1><img src="/pwa/icon-192.png" alt="" width="48" height="48"> {{.In.Name}}</h1>
{{if .Settings}}{{.Settings}}
<form method="post" action="/instance"><h2>Instance</h2><input type="hidden" name="csrf" value="demo">
<input name="name" value="{{.In.Name}}" aria-label="name"> <input type="color" name="accent" value="{{.In.Accent}}" aria-label="accent">
<select name="theme" aria-label="theme"><option>system<option>light<option>dark</select> <select name="lang" aria-label="lang"><option>cs<option>en</select>
<button>OK</button></form>
<form method="post" action="/logout"><input type="hidden" name="csrf" value="demo"><button>Logout</button></form>
{{else}}<form method="post" action="/login"><button>Login</button></form>{{end}}
</body></html>`))

type demo struct {
	mu     sync.Mutex
	in     push.Instance
	logged bool
}

func (d *demo) instance(context.Context) (push.Instance, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.in, nil
}

func main() {
	addr := flag.String("addr", "127.0.0.1:8437", "address to listen on")
	flag.Parse()
	if err := run(*addr); err != nil {
		log.Fatal(err)
	}
}

func run(addr string) error {
	dir, err := os.MkdirTemp("", "kachana-push-demo-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	db, err := pushtest.Open(dir, push.Schema)
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.Exec("INSERT INTO users (id, name_key) VALUES (?, 'demo')", user); err != nil {
		return err
	}

	d := &demo{in: push.Instance{Name: "Kachana", AnonName: "Anonymní kachna", Lang: "cs", Accent: "#0e9f6e", Theme: "system"}}
	svc, err := push.New(context.Background(), push.Config{
		Store: &push.SQLStore{DB: db}, Instance: d.instance, PublicURL: &url.URL{Scheme: "http", Host: addr},
	})
	if err != nil {
		return err
	}
	defer svc.Close()

	mux := http.NewServeMux()
	public := svc.Public()
	for _, p := range push.PublicPaths {
		mux.Handle(p, public)
	}
	home := func(w http.ResponseWriter, r *http.Request) {
		in, _ := d.instance(r.Context())
		d.mu.Lock()
		p := push.Page{Lang: in.Lang, Theme: in.Theme}
		if d.logged {
			p.UserID, p.CSRF = user, csrf
		}
		d.mu.Unlock()
		var settings template.HTML
		head, err := svc.Head(r.Context(), p)
		if err == nil && p.UserID != 0 {
			settings, err = svc.Settings(r.Context(), p)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		page.Execute(w, map[string]any{"In": in, "Head": head, "Settings": settings})
	}
	mux.HandleFunc("GET /{$}", home)
	mux.HandleFunc("GET /settings", home)

	post := func(path string, h func(http.ResponseWriter, *http.Request)) {
		mux.HandleFunc("POST "+path, func(w http.ResponseWriter, r *http.Request) {
			if path != "/login" && r.PostFormValue("csrf") != csrf {
				http.Error(w, "csrf", http.StatusForbidden)
				return
			}
			h(w, r)
		})
	}
	login := func(on bool, query string, args ...any) func(http.ResponseWriter, *http.Request) {
		return func(w http.ResponseWriter, r *http.Request) {
			if _, err := db.ExecContext(r.Context(), query, args...); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			d.mu.Lock()
			d.logged = on
			d.mu.Unlock()
			http.Redirect(w, r, "/", http.StatusSeeOther)
		}
	}
	post("/login", login(true, "INSERT OR IGNORE INTO sessions (token_hash, user_id, expires_at) VALUES (?, ?, ?)",
		session, user, time.Now().Add(24*time.Hour).Unix()))
	post("/logout", login(false, "DELETE FROM sessions"))
	post("/instance", func(w http.ResponseWriter, r *http.Request) {
		d.mu.Lock()
		d.in.Name, d.in.Accent = r.PostFormValue("name"), r.PostFormValue("accent")
		d.in.Theme, d.in.Lang = r.PostFormValue("theme"), r.PostFormValue("lang")
		d.mu.Unlock()
		http.Redirect(w, r, "/", http.StatusSeeOther)
	})
	post("/push/subscribe", func(w http.ResponseWriter, r *http.Request) { svc.HandleSubscribe(w, r, session) })
	post("/push/unsubscribe", svc.HandleUnsubscribe)
	post("/push/test", func(w http.ResponseWriter, r *http.Request) { svc.HandleTest(w, r, user) })
	post("/push/prefs", func(w http.ResponseWriter, r *http.Request) { svc.HandlePrefs(w, r, user) })

	srv := &http.Server{Addr: addr, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", csp)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		mux.ServeHTTP(w, r)
	})}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		srv.Close()
	}()
	log.Printf("http://%s", addr)
	if err := srv.ListenAndServe(); err != http.ErrServerClosed {
		return err
	}
	return nil
}
