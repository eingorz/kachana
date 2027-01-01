// Package web serves the HTML interface.
package web

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"math/rand/v2"
	"net/http"
	"net/netip"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/eingorz/kachana/internal/auth"
	"github.com/eingorz/kachana/internal/config"
	"github.com/eingorz/kachana/internal/i18n"
	"github.com/eingorz/kachana/internal/markup"
	"github.com/eingorz/kachana/internal/push"
	"github.com/eingorz/kachana/internal/store"
)

//go:embed static templates
var assets embed.FS

// ProjectURL is where the small project link in the settings leads.
const ProjectURL = "https://github.com/eingorz/kachana"

type Server struct {
	store     *store.Store
	cfg       *config.Config
	log       *log.Logger
	pages     map[string]*template.Template
	parts     *template.Template // parts.html alone
	version   string             // hash of the static files, for cache busting
	mark      template.HTML      // the logo of Kachana, also the default mascot
	setupCode string
	ready     atomic.Bool // an admin exists
	logins    *auth.Limiter
	posting   *auth.Limiter
	reacting  *auth.Limiter
	searching *auth.Limiter
	reporting *auth.Limiter
	uploads   uploadCount
	packs     packs
	cookie    string
	push      *push.Service
	live      *hub
	cursors   sealer        // of the feed
	seed      func() uint64 // for the random order of a new feed

	// ImportCommand brings in a dump of BORD on this machine. The setup shows it.
	ImportCommand string
	// Release and LastBackup are for the overview. LastBackup returns the time
	// of the newest backup, zero when there is none, and its size.
	Release    string
	LastBackup func() (time.Time, int64, error)
}

// New prepares the server; Close ends its background work.
func New(st *store.Store, cfg *config.Config, lg *log.Logger) (*Server, error) {
	return newServer(st, cfg, lg, nil)
}

// newServer takes the client for push services, which only tests replace.
func newServer(st *store.Store, cfg *config.Config, lg *log.Logger, pushClient *http.Client) (*Server, error) {
	s := &Server{
		store: st, cfg: cfg, log: lg,
		setupCode: auth.Token(),
		live:      newHub(),
		cursors:   newSealer(),
		seed:      rand.Uint64,
		logins:    auth.NewLimiter(15*time.Minute, st.Now),
		posting:   auth.NewLimiter(time.Minute, st.Now),
		reacting:  auth.NewLimiter(time.Minute, st.Now),
		searching: auth.NewLimiter(time.Minute, st.Now),
		reporting: auth.NewLimiter(time.Hour, st.Now),
	}
	// Browsers share cookies between ports of one host, so the port is part
	// of the name and two local instances do not log each other out.
	s.cookie = "kachana_" + cfg.PublicURL.Port()
	if cfg.Secure() {
		s.cookie = "__Host-kachana"
	}
	has, err := st.HasUsers(context.Background())
	if err != nil {
		return nil, err
	}
	s.ready.Store(has)

	h := sha256.New()
	err = fs.WalkDir(assets, "static", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := assets.ReadFile(p)
		h.Write(b)
		// It uses currentColor, so it is put into the page to get the colour of the text.
		if p == "static/mark.svg" {
			s.mark = template.HTML(b)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	s.version = hex.EncodeToString(h.Sum(nil))[:12]
	if err := s.parseTemplates(); err != nil {
		return nil, err
	}
	s.push, err = push.New(context.Background(), push.Config{Store: st.Push(), Instance: s.pushInstance,
		PublicURL: cfg.PublicURL, Log: lg, Client: pushClient})
	return s, err
}

func (s *Server) Close() {
	s.EndStreams()
	s.push.Close()
}

func (s *Server) pushInstance(ctx context.Context) (push.Instance, error) {
	st, err := s.store.Settings(ctx)
	in := push.Instance{Name: st.Name, AnonName: st.AnonName, Lang: st.Lang, Accent: st.Accent, Theme: st.Theme}
	if v := st.Brand.Icon.Version; v != "" {
		for _, purpose := range []string{"any", "maskable"} {
			for _, size := range []string{"192", "512"} {
				name := map[string]string{"any": "icon-", "maskable": "maskable-"}[purpose] + size
				in.Icons = append(in.Icons, push.Icon{Src: brandURL(name, v), Sizes: size + "x" + size, Type: "image/png", Purpose: purpose})
			}
		}
		in.TouchIcon = brandURL("touch-180", v)
		if st.Brand.Badge.Set() {
			in.Badge = brandURL("badge-96", v)
		}
	}
	return in, err
}

// SetupURL is the one-time link that creates the admin, or "" when done.
func (s *Server) SetupURL() string {
	if s.ready.Load() {
		return ""
	}
	return s.cfg.Link("/setup?code=" + s.setupCode)
}

// LocalSetupURL is the same link for people in the network of the server.
func (s *Server) LocalSetupURL() string {
	if s.ready.Load() {
		return ""
	}
	return s.cfg.LocalLink("/setup?code=" + s.setupCode)
}

// siteLink is a link to pass on. Local is empty when one address is enough.
type siteLink struct{ Public, Local string }

// As gives the link a name for readers of the screen.
func (l siteLink) As(name string) namedLink { return namedLink{l, name} }

type namedLink struct {
	siteLink
	Name string
}

func (s *Server) link(path string) siteLink { return siteLink{s.cfg.Link(path), s.cfg.LocalLink(path)} }

type level int

const (
	public level = iota // no login needed
	member
	mod
	admin
)

// httpError is an error with a page of its own.
type httpError struct {
	status int
	key    string
}

func (e httpError) Error() string { return e.key }

var (
	errNotFound  = httpError{http.StatusNotFound, "error.not_found"}
	errForbidden = httpError{http.StatusForbidden, "error.forbidden"}
	errCSRF      = httpError{http.StatusForbidden, "error.csrf"}
	errBadInput  = httpError{http.StatusBadRequest, "error.bad_input"}
)

// errLoggedOut leads to the login page.
var errLoggedOut = errors.New("the login ended")

// formError is shown next to the form that caused it.
type formError struct {
	key  string
	args []any
}

func (e formError) Error() string { return e.key }

func invalid(key string, args ...any) error { return formError{key, args} }

// request is what every handler works with.
type request struct {
	*http.Request
	w        http.ResponseWriter
	s        *Server
	user     *store.User // nil when not logged in
	csrf     string
	settings store.Settings
	lang     string
	files    map[string]*os.File // uploaded, see readMultipart
	uploader int64               // whose files they are
	level    level               // what the address asks for
}

func (q *request) T(key string, args ...any) string { return i18n.T(q.lang, key, args...) }

func (q *request) redirect(to string) error {
	http.Redirect(q.w, q.Request, to, http.StatusSeeOther)
	return nil
}

func (q *request) id(name string) (int64, error) {
	n, err := strconv.ParseInt(q.PathValue(name), 10, 64)
	if err != nil || n < 1 {
		return 0, errNotFound
	}
	return n, nil
}

func (q *request) text(name string) string {
	return strings.TrimSpace(strings.ReplaceAll(q.PostFormValue(name), "\r\n", "\n"))
}

// Handler builds the routes. Everything that is not marked public needs a
// login, including addresses that do not exist.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	on := func(pattern string, l level, h func(*request) error) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) { s.serve(w, r, l, h) })
	}

	static := http.FileServerFS(assets)
	mux.HandleFunc("GET /static/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=3600")
		if r.URL.Query().Get("v") == s.version {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		static.ServeHTTP(w, r)
	})
	mux.HandleFunc("GET /accent/{color}", s.accentCSS)
	mux.HandleFunc("GET /brand.css", s.brandCSS)
	mux.HandleFunc("GET /brand/{name}", s.brandFile)
	app := s.push.Public()
	for _, p := range push.PublicPaths {
		mux.Handle(p, app)
	}

	on("GET /setup", public, s.setupPage)
	on("POST /setup", public, s.setup)
	on("GET /setup/{step}", admin, s.setupStep)
	on("POST /setup/{step}", admin, s.saveSetupStep)
	on("GET /login", public, s.loginPage)
	on("POST /login", public, s.login)
	on("GET /invite", public, s.invitePage)
	on("POST /invite", public, s.openInvite)
	on("GET /invite/{token...}", public, s.registerPage)
	on("POST /invite/{token...}", public, s.register)
	on("GET /password/{token}", public, s.passwordLinkPage)
	on("POST /password/{token}", public, s.passwordLink)
	on("POST /logout", member, s.logout)

	on("/", member, func(*request) error { return errNotFound })
	on("GET /{$}", member, s.home)
	on("GET /rules", member, s.rules)
	on("GET /search", member, s.search)
	on("GET /people", member, s.people)
	on("GET /new", member, s.newThreadPage)
	on("POST /new", member, s.newThread)
	on("GET /b/{board}", member, s.board)
	on("POST /b/{board}", member, s.newThread)
	on("GET /b/{board}/catalog", member, s.catalog)
	on("GET /b/{board}/archive", member, s.archive)
	on("GET /t/{id}", member, s.thread)
	on("POST /t/{id}", member, s.reply)
	on("GET /t/{id}/live", member, s.liveThread)
	on("GET /feed", member, s.feed)
	on("GET /feed/more", member, s.moreFeed)
	on("POST "+feedSeenPath, member, s.feedSeen)
	on("GET /p/{id}/reply", member, s.replyPage)
	on("GET /p/{id}", member, s.gotoPost)
	on("GET /p/{id}/preview", member, s.previewPost)
	on("GET /p/{id}/react", member, s.reactPage)
	on("POST /p/{id}/react", member, s.react)
	on("POST /p/{id}/delete", member, s.deletePost)
	on("GET /p/{id}/report", member, s.reportPage)
	on("POST /p/{id}/report", member, s.report)
	on("GET /u/{name}", member, s.profile)
	on("GET /file/{key}", member, s.file)
	on("GET /settings", member, s.settingsPage)
	on("POST /settings", member, s.saveSettings)
	on("POST /settings/password", member, s.changePassword)
	on("POST /settings/identity", member, s.identity)

	on("POST /push/subscribe", member, s.pushSubscribe)
	on("POST /push/unsubscribe", member, func(q *request) error { s.push.HandleUnsubscribe(q.w, q.Request); return nil })
	on("POST /push/test", member, func(q *request) error { s.push.HandleTest(q.w, q.Request, q.user.ID); return nil })
	on("POST /push/prefs", member, func(q *request) error { s.push.HandlePrefs(q.w, q.Request, q.user.ID); return nil })

	on("POST /t/{id}/lock", mod, s.lockThread)
	on("POST /t/{id}/delete", mod, s.deleteThread)
	on("GET /mod", mod, s.overview)
	on("GET /mod/stats", mod, s.stats)
	on("GET /mod/reports", mod, s.reports)
	on("POST /mod/reports/{id}/close", mod, s.closeReports)
	on("GET /mod/invites", mod, s.invites)
	on("POST /mod/invites", mod, s.newInvite)
	on("POST /mod/invites/{id}/revoke", mod, s.revokeInvite)
	on("GET /mod/users", mod, s.users)
	on("POST /mod/users/{id}/ban", mod, s.ban)
	on("POST /mod/users/{id}/unban", mod, s.unban)

	on("POST /admin/users/{id}/role", admin, s.setRole)
	on("POST /admin/users/{id}/password", admin, s.newPasswordLink)
	on("GET /admin/boards", admin, s.boardsList)
	on("POST /admin/boards", admin, s.saveBoard)
	on("POST /admin/boards/order", admin, s.orderBoards)
	on("POST /admin/boards/move", admin, s.moveBoard)
	on("POST /admin/boards/{id}/delete", admin, s.deleteBoard)
	on("POST /admin/categories", admin, s.saveCategory)
	on("POST /admin/categories/{id}/delete", admin, s.deleteCategory)
	on("GET /admin/reactions", admin, s.reactionsPage)
	on("POST /admin/reactions", admin, s.saveReaction)
	on("POST /admin/reactions/order", admin, s.orderReactions)
	on("POST /admin/reactions/move", admin, s.moveReaction)
	on("GET /admin/reactions/export", admin, s.exportReactions)
	on("POST /admin/reactions/import", admin, s.readPack)
	on("GET /admin/reactions/import/{token}", admin, s.packPage)
	on("POST /admin/reactions/import/{token}", admin, s.savePack)
	on("GET /admin/reactions/import/{token}/{n}", admin, s.packImage)
	on("GET /admin/instance", admin, s.instancePage)
	on("POST /admin/instance", admin, s.saveInstance)
	on("GET /admin/instance/wordmark", admin, s.wordmarkPart)
	on("POST /admin/instance/{kind}", admin, s.saveBrand)

	on("GET /admin/log", admin, s.moderationLog)

	cross := http.NewCrossOriginProtection()
	if err := cross.AddTrustedOrigin(s.cfg.PublicURL.String()); err != nil {
		s.log.Print(err)
	}
	// A proxy can change the host, then only the origin tells where a form is from.
	if u := s.cfg.LocalURL; u != nil {
		if err := cross.AddTrustedOrigin(u.String()); err != nil {
			s.log.Print(err)
		}
	}
	guarded := cross.Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; img-src 'self' blob:; media-src 'self' blob:; style-src 'self'; script-src 'self'; "+
			"font-src 'self'; connect-src 'self'; manifest-src 'self'; worker-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("X-Robots-Tag", "noindex, nofollow")
		if s.cfg.Secure() {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		guarded.ServeHTTP(w, r)
	})
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request, l level, h func(*request) error) {
	q := &request{Request: r, w: w, s: s, lang: "cs", level: l}
	defer func() {
		if v := recover(); v != nil {
			if v == http.ErrAbortHandler {
				panic(v)
			}
			s.fail(q, errors.New("panic"))
			s.log.Printf("panic in %s: %v", r.Pattern, v)
		}
		q.closeFiles()
	}()
	w.Header().Set("Cache-Control", "no-store")
	if err := q.authenticate(); err != nil {
		s.fail(q, err)
		return
	}
	if q.user == nil {
		if !s.ready.Load() && r.URL.Path != "/setup" {
			q.redirect("/setup")
			return
		}
		if l > public {
			if r.Method == http.MethodGet && r.URL.Path != "/" {
				q.redirect("/login?next=" + template.URLQueryEscaper(r.URL.RequestURI()))
			} else {
				q.redirect("/login")
			}
			return
		}
	}
	if err := q.allowed(); err != nil {
		s.fail(q, err)
		return
	}
	if r.Method == http.MethodPost {
		err := q.parseForm()
		if err == nil {
			err = q.recheck()
		}
		if err != nil {
			s.fail(q, err)
			return
		}
	}
	if q.user != nil {
		q.Request = r.WithContext(store.By(r.Context(), q.user))
	}
	if err := h(q); err != nil {
		s.fail(q, err)
	}
	// Any action may change what others see, or end a login. Waking a stream
	// for nothing costs two small queries. Only scrolling does not count.
	if r.Method == http.MethodPost && r.URL.Path != feedSeenPath {
		s.live.wake()
	}
}

func (q *request) allowed() error {
	if q.level == mod && !q.user.IsMod() || q.level == admin && !q.user.IsAdmin() {
		return errForbidden
	}
	return nil
}

// recheck makes sure that the login and the role are still what they were when
// the request began. A body can take an hour to arrive and an image has to wait
// for its turn; a ban in the meantime must count.
func (q *request) recheck() error {
	if q.user == nil {
		return nil
	}
	id := q.user.ID
	if err := q.authenticate(); err != nil {
		return err
	}
	if q.user == nil || q.user.ID != id {
		q.user = nil
		return errLoggedOut
	}
	return q.allowed()
}

// authenticate finds out who is asking and loads the settings. A stream does
// it again and again while it is open.
func (q *request) authenticate() error {
	var err error
	if q.settings, err = q.s.store.Settings(q.Context()); err != nil {
		return err
	}
	q.user, q.csrf, q.lang = nil, "", q.settings.Lang
	if c, err := q.Cookie(q.s.cookie); err == nil {
		ses, err := q.s.store.Session(q.Context(), c.Value)
		if err == nil {
			q.user, q.csrf = ses.User, ses.CSRF
			if q.user.Lang != "" {
				q.lang = q.user.Lang
			}
			return nil
		}
		if !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}
	if m := i18n.Match(q.Header.Get("Accept-Language")); m != "" {
		q.lang = m
	}
	return nil
}

// parseForm limits the body and checks the CSRF token of logged-in users.
// Forms without a session rely on the cross-origin check around the router.
func (q *request) parseForm() error {
	limit := int64(maxForm)
	multi := strings.HasPrefix(q.Header.Get("Content-Type"), "multipart/form-data")
	var files map[string]int64
	if multi && q.user != nil {
		files = q.fileLimits()
	}
	for _, n := range files {
		limit += n
	}
	q.Body = http.MaxBytesReader(q.w, q.Body, limit)
	var err error
	if multi {
		err = q.readMultipart(files)
	} else {
		err = q.ParseForm()
	}
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		return tooLarge(q)
	}
	var file *os.PathError // the server's own trouble, such as a full disk
	var known httpError
	if errors.As(err, &file) || errors.As(err, &known) || errors.Is(err, store.ErrNoSpace) {
		return err
	}
	if err != nil {
		return errBadInput
	}
	if q.user != nil && subtle.ConstantTimeCompare([]byte(q.PostFormValue("csrf")), []byte(q.csrf)) != 1 {
		return errCSRF
	}
	return nil
}

// fail renders the error page. Unexpected errors are logged, not shown.
func (s *Server) fail(q *request, err error) {
	if errors.Is(err, errLoggedOut) {
		q.redirect("/login")
		return
	}
	var he httpError
	if !errors.As(err, &he) {
		var fe formError
		switch {
		case errors.Is(err, store.ErrNotFound):
			he = errNotFound
		case errors.As(err, &fe):
			he = httpError{http.StatusUnprocessableEntity, q.T(fe.key, fe.args...)}
		case errors.Is(err, context.Canceled):
			return
		case errors.Is(err, store.ErrNoSpace) || errors.Is(err, syscall.ENOSPC):
			s.log.Printf("%s %s: %v", q.Method, q.Pattern, err)
			he = httpError{http.StatusInsufficientStorage, "error.disk"}
		default:
			s.log.Printf("%s %s: %v", q.Method, q.Pattern, err)
			he = httpError{http.StatusInternalServerError, "error.internal"}
		}
	}
	if err := q.render(he.status, "error", q.T("error.title"), q.T(he.key)); err != nil {
		s.log.Print(err)
		http.Error(q.w, http.StatusText(he.status), he.status)
	}
}

// page is the root value of every template.
type page struct {
	*request
	Name       string // of the template
	Title      string
	Data       any
	Error      string
	Notice     string
	Version    string
	Drawing    template.HTML // the default mascot
	Accent     string        // without #
	Theme      string
	ProjectURL string
	Boards     []store.Board // links in the header
	Board      string        // where the viewer is, or ""
	Head       template.HTML // manifest and push
	Reports    int           // open ones, for moderators
}

func (p page) N(key string, n int) string { return i18n.N(p.lang, key, n) }
func (p page) Lang() string               { return p.lang }
func (p page) User() *store.User          { return p.user }
func (p page) CSRF() string               { return p.csrf }
func (p page) Settings() store.Settings   { return p.settings }
func (p page) VideoMB() int64             { return p.settings.VideoBytes() >> 20 }
func (p page) Path() string               { return p.URL.Path }

// Mark is the logo of Kachana next to its name. An instance with a name, a logo
// or an icon of its own does not get it.
func (p page) Mark() template.HTML {
	if b := p.settings.Brand; p.settings.Name != store.DefaultName || p.LogoText() != "" || b.Logo.Set() || b.Icon.Set() {
		return ""
	}
	return p.s.mark
}

// Member is true on the pages of the site itself. The setup has no menus.
func (p page) Member() bool { return p.user != nil && !strings.HasPrefix(p.Name, "setup") }

// Tab is the part of the site the bar on a phone marks as current.
func (p page) Tab() string {
	switch {
	case p.Path() == "/feed" || p.Path() == "/search":
		return p.Path()[1:]
	case p.Name == "new":
		return "new"
	case oneOf(p.Name, "home", "board", "catalog", "archive", "thread"):
		return "boards"
	case oneOf(p.Name, "error", "react", "report"):
		return ""
	}
	return "me"
}

// Ago is a short age for lists.
func (p page) Ago(t time.Time) string {
	d := p.s.store.Now().Sub(t)
	switch {
	case d < time.Hour:
		return strconv.Itoa(max(1, int(d/time.Minute))) + "m"
	case d < 24*time.Hour:
		return strconv.Itoa(int(d/time.Hour)) + "h"
	}
	return strconv.Itoa(int(d/(24*time.Hour))) + "d"
}

// Clock is the time of day, with the date unless it is today.
func (p page) Clock(t time.Time) string {
	if now := p.s.store.Now(); t.YearDay() == now.YearDay() && t.Year() == now.Year() {
		return t.Format("15:04")
	}
	return p.Date(t)
}

func (p page) Date(t time.Time) string {
	if p.lang == "cs" {
		return t.Format("2. 1. 2006 15:04")
	}
	return t.Format("2 Jan 2006 15:04")
}

func (p page) pushPage() push.Page {
	pp := push.Page{CSRF: p.csrf, Lang: p.lang, Theme: p.Theme}
	if p.user != nil {
		pp.UserID = p.user.ID
	}
	return pp
}

// PushSettings is the notification section of the settings.
func (p page) PushSettings() (template.HTML, error) {
	return p.s.push.Settings(p.Context(), p.pushPage())
}

func (q *request) render(status int, name, title string, data any) error {
	return q.renderErr(status, name, title, data, nil)
}

// page fills in what every template can use.
func (q *request) page(title string, data any) page {
	p := page{request: q, Title: title, Data: data, Version: q.s.version, Drawing: q.s.mark, ProjectURL: ProjectURL,
		Accent: q.settings.Accent, Theme: q.settings.Theme}
	if q.user != nil {
		if q.user.Accent != "" {
			p.Accent = q.user.Accent
		}
		if q.user.Theme != "" {
			p.Theme = q.user.Theme
		}
	}
	p.Accent = strings.TrimPrefix(p.Accent, "#")
	return p
}

// renderErr shows a page together with the form error that led back to it.
func (q *request) renderErr(status int, name, title string, data any, formErr error) error {
	p := q.page(title, data)
	p.Name = name
	if d, ok := data.(interface{ boardSlug() string }); ok {
		p.Board = d.boardSlug()
	}
	if p.Member() {
		cats, err := q.s.store.Categories(q.Context())
		if err != nil {
			return err
		}
		for _, c := range cats {
			p.Boards = append(p.Boards, c.Boards...)
		}
	}
	if p.Member() && q.user.IsMod() {
		var err error
		if p.Reports, err = q.s.store.OpenReports(q.Context()); err != nil {
			return err
		}
	}
	if k := "flash." + q.URL.Query().Get("ok"); i18n.Has(k) {
		p.Notice = q.T(k)
	}
	var fe formError
	if errors.As(formErr, &fe) {
		p.Error, p.Notice = q.T(fe.key, fe.args...), ""
	} else if formErr != nil {
		return formErr
	}
	var err error
	if p.Head, err = q.s.push.Head(q.Context(), p.pushPage()); err != nil {
		return err
	}
	return q.write(status, q.s.pages[name], "layout", p)
}

// part renders one template of parts.html on its own, for scripts.
func (q *request) part(name string, v any) (string, error) {
	var b strings.Builder
	err := q.s.parts.ExecuteTemplate(&b, name, pair{q.page("", nil), v})
	return b.String(), err
}

func (q *request) renderPart(status int, name string, v any) error {
	return q.write(status, q.s.parts, name, pair{q.page("", nil), v})
}

func (q *request) write(status int, t *template.Template, name string, data any) error {
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, name, data); err != nil {
		return err
	}
	q.w.Header().Set("Content-Type", "text/html; charset=utf-8")
	q.w.WriteHeader(status)
	_, _ = buf.WriteTo(q.w)
	return nil
}

// pair hands a value to a template of parts.html together with the page.
type pair struct {
	P page
	V any
}

// leadingQuotes are the >>numbers a reply starts with, noise in a short list.
var leadingQuotes = regexp.MustCompile(`^(>>\d+\s*)+`)

func (s *Server) parseTemplates() error {
	funcs := template.FuncMap{
		"pair": func(p page, v any) pair { return pair{p, v} },
		"presets": func() []string {
			return []string{"#e5b800", "#9ece6a", "#ff5c57", "#7aa2f7", "#c026d3", "#f76b15", "#c9c9c4"}
		},
		"oneach":   func(s ...string) []string { return s },
		"wordmark": wordmark,
		"preview":  func(s string) template.HTML { return markup.Preview(s, 160) },
		"unquoted": func(s string) string { return leadingQuotes.ReplaceAllString(s, "") },
		"ticks":    ticks,
		"mmss": func(d time.Duration) string {
			s := int(max(d, time.Second).Round(time.Second) / time.Second)
			return fmt.Sprintf("%d:%02d", s/60, s%60)
		},
		"within": within,
		"tall":   tall,
		"high":   high,
		"inPost": func(f *store.File) box { return within(f, f.Width, postHeight) },
		"iso":    func(t time.Time) string { return t.UTC().Format(time.RFC3339) },
		"kb":     size,
		"pct":    func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) + "%" },
	}
	base, err := template.New("").Funcs(funcs).ParseFS(assets, "templates/layout.html", "templates/parts.html")
	if err != nil {
		return err
	}
	// A template that has been executed cannot be cloned, so this is a copy.
	s.parts = template.Must(base.Clone())
	names, err := fs.Glob(assets, "templates/*.html")
	if err != nil {
		return err
	}
	s.pages = map[string]*template.Template{}
	for _, n := range names {
		name := strings.TrimSuffix(path.Base(n), ".html")
		if name == "layout" || name == "parts" {
			continue
		}
		t := template.Must(base.Clone())
		if _, err := t.ParseFS(assets, n); err != nil {
			return err
		}
		s.pages[name] = t
	}
	return nil
}

// clientIP is used only to limit attempts. X-Forwarded-For counts only when
// the connection comes from a proxy the operator named, and then the nearest
// address that is not such a proxy wins.
func (s *Server) clientIP(r *http.Request) string {
	trusted := func(ip netip.Addr) bool {
		for _, p := range s.cfg.TrustedProxies {
			if p.Contains(ip) {
				return true
			}
		}
		return false
	}
	ap, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	ip := ap.Addr().Unmap()
	if trusted(ip) {
		hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
		for i := len(hops) - 1; i >= 0 && trusted(ip); i-- {
			next, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
			if err != nil {
				break
			}
			ip = next.Unmap()
		}
	}
	if ip.Is6() {
		// One household usually controls a whole /64.
		p, _ := ip.WithZone("").Prefix(64)
		return p.String()
	}
	return ip.String()
}
