package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eingorz/kachana/internal/config"
	"github.com/eingorz/kachana/internal/store"
)

const pw = "tajneheslo"

type env struct {
	t     *testing.T
	st    *store.Store
	app   *Server
	srv   *httptest.Server
	clock time.Time // only read, see setClock
	tick  sync.Mutex
	dir   string
}

func newEnv(t *testing.T) *env { return newEnvWith(t, nil) }

func newEnvWith(t *testing.T, pushClient *http.Client) *env {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, st: st, clock: time.Now(), dir: dir}
	st.Now = func() time.Time {
		e.tick.Lock()
		defer e.tick.Unlock()
		return e.clock
	}
	cfg := &config.Config{Port: 8080, PublicURL: &url.URL{Scheme: "http", Host: "kachna.test:9000"}}
	if e.app, err = newServer(st, cfg, log.New(io.Discard, "", 0), pushClient); err != nil {
		t.Fatal(err)
	}
	e.srv = httptest.NewServer(e.app.Handler())
	t.Cleanup(func() {
		// Close waits for every request. After a failure some may never end, and
		// the test would hang instead of saying what was wrong.
		if t.Failed() {
			e.srv.CloseClientConnections()
		}
		e.srv.Close()
		e.app.Close()
		st.Close()
	})
	return e
}

// setClock moves the time. Notifications look at it in the background.
func (e *env) setClock(t time.Time) {
	e.tick.Lock()
	defer e.tick.Unlock()
	e.clock = t
}

type client struct {
	*env
	http *http.Client
	name string
	csrf string
}

func (e *env) client() *client {
	jar, _ := cookiejar.New(nil)
	return &client{env: e, http: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}}
}

type response struct {
	code     int
	body     string
	location string
	header   http.Header
}

var csrfRe = regexp.MustCompile(`name="csrf" value="([^"]+)"`)

func (c *client) do(req *http.Request) response {
	c.t.Helper()
	req.Header.Set("Accept-Language", "cs")
	r, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer r.Body.Close()
	b, err := io.ReadAll(r.Body)
	if err != nil {
		c.t.Fatal(err)
	}
	if m := csrfRe.FindSubmatch(b); m != nil {
		c.csrf = string(m[1])
	}
	return response{r.StatusCode, string(b), r.Header.Get("Location"), r.Header}
}

func (c *client) get(path string) response {
	c.t.Helper()
	req, _ := http.NewRequest("GET", c.srv.URL+path, nil)
	return c.do(req)
}

// post sends a form; the value of "@field" is uploaded as a file.
func (c *client) post(path string, kv ...string) response {
	c.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mw.WriteField("csrf", c.csrf)
	for i := 0; i < len(kv); i += 2 {
		if f, ok := strings.CutPrefix(kv[i], "@"); ok {
			w, _ := mw.CreateFormFile(f, "tajne-jmeno-souboru.png")
			io.WriteString(w, kv[i+1])
		} else {
			mw.WriteField(kv[i], kv[i+1])
		}
	}
	mw.Close()
	req, _ := http.NewRequest("POST", c.srv.URL+path, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return c.do(req)
}

func (c *client) must(r response, code int) response {
	c.t.Helper()
	if r.code != code {
		c.t.Fatalf("status %d, want %d; location %q\n%s", r.code, code, r.location, r.body)
	}
	return r
}

func (c *client) login() *client {
	c.t.Helper()
	c.must(c.post("/login", "name", c.name, "password", pw), 303)
	c.get("/")
	return c
}

// setup creates the admin through the one-time link.
func (e *env) setup() *client {
	e.t.Helper()
	c := e.client()
	c.name = "sef"
	u, _ := url.Parse(e.app.SetupURL())
	c.must(c.get(u.RequestURI()), 200)
	c.must(c.post(u.RequestURI(), "name", c.name, "password", pw, "password2", pw), 303)
	c.must(c.get("/"), 200)
	return c
}

func (admin *client) invite() string {
	admin.t.Helper()
	admin.must(admin.post("/mod/invites", "uses", "1", "days", "7"), 303)
	m := regexp.MustCompile(`http://kachna\.test:9000(/invite/[\w-]+)`).FindStringSubmatch(admin.get("/mod/invites").body)
	if m == nil {
		admin.t.Fatal("invite link with the public URL not found")
	}
	return m[1]
}

func (admin *client) member(name string, role store.Role) *client {
	admin.t.Helper()
	c := admin.client()
	c.name = name
	link := admin.invite()
	c.must(c.post(link, "name", name, "password", pw, "password2", pw), 303)
	if role != store.RoleUser {
		admin.must(admin.post(fmt.Sprintf("/admin/users/%d/role", admin.userID(name)), "role", string(role)), 303)
	}
	c.must(c.get("/"), 200)
	return c
}

func (e *env) userID(name string) int64 {
	e.t.Helper()
	u, err := e.st.UserByName(context.Background(), name)
	if err != nil {
		e.t.Fatal(err)
	}
	return u.ID
}

func (admin *client) board(slug, limit string) {
	admin.t.Helper()
	admin.must(admin.post("/admin/categories", "name", "Kategorie", "position", "0"), 303)
	admin.must(admin.post("/admin/boards", "slug", slug, "name", "Board "+slug, "category", "1", "position", "0", "thread_limit", limit), 303)
}

// thread starts one, with a small picture unless the test brings a file.
func (c *client) thread(board string, kv ...string) string {
	c.t.Helper()
	if !slices.Contains(kv, "@image") {
		kv = append(slices.Clone(kv), "@image", small)
	}
	return strings.TrimPrefix(c.must(c.post("/b/"+board, kv...), 303).location, "/t/")
}

func (c *client) reply(thread string, kv ...string) string {
	c.t.Helper()
	_, id, _ := strings.Cut(c.must(c.post("/t/"+thread, kv...), 303).location, "#p")
	return id
}

var small = picture(8, 8)

func picture(w, h int) string {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 90, 255})
		}
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.String()
}

func atoi(t *testing.T, s string) int64 {
	t.Helper()
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func contains(t *testing.T, body string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(body, w) {
			t.Errorf("missing %q", w)
		}
	}
}

// article cuts one post out of a page.
func article(t *testing.T, body, id string) string {
	t.Helper()
	_, rest, ok := strings.Cut(body, `id="p`+id+`"`)
	if !ok {
		t.Fatalf("post %s is not on the page", id)
	}
	a, _, _ := strings.Cut(rest, "</article>")
	return a
}

func TestSetupInviteRegister(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	guest := e.client()
	guest.must(guest.get("/"), 303)
	contains(t, guest.get("/setup").body, "server vypsal do terminálu")
	guest.must(guest.post("/setup?code=spatny", "name", "x1", "password", pw, "password2", pw), 403)

	admin := e.setup()
	if e.app.SetupURL() != "" {
		t.Error("setup link still offered")
	}
	guest.must(guest.post("/setup?code="+e.app.setupCode, "name", "druhy", "password", pw, "password2", pw), 303)
	if _, err := e.st.UserByName(context.Background(), "druhy"); err == nil {
		t.Fatal("setup worked twice")
	}

	link := admin.invite()
	contains(t, guest.must(guest.get(link), 200).body, "Autora anonymního postu vidí admin")
	contains(t, guest.must(guest.post(link, "name", "SEF", "password", pw, "password2", pw), 422).body, "zabrané")
	contains(t, guest.must(guest.post(link, "name", "pepa", "password", "kratke", "password2", "kratke"), 422).body, "aspoň 8")
	guest.must(guest.post(link, "name", "Jiří", "password", pw, "password2", pw), 303)
	contains(t, guest.must(guest.get("/"), 200).body, "Jiří")

	other := e.client()
	other.must(other.get(link), 404)
	other.must(other.post(link, "name", "treti", "password", pw, "password2", pw), 404)

	// Expired and revoked invites do not work either.
	link = admin.invite()
	e.setClock(e.clock.AddDate(0, 0, 8))
	other.must(other.get(link), 404)
	link = admin.invite()
	other.must(other.get(link), 200)
	id := regexp.MustCompile(`/mod/invites/(\d+)/revoke`).FindStringSubmatch(admin.get("/mod/invites").body)[1]
	admin.must(admin.post("/mod/invites/"+id+"/revoke"), 303)
	other.must(other.get(link), 404)
}

func TestNothingVisibleWithoutLogin(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.board("b", "10")
	id := admin.thread("b", "subject", "TAJNYPREDMET", "body", "TAJNYTEXT", "@image", picture(50, 40))
	file := regexp.MustCompile(`/file/[\w-]{32}`).FindString(admin.get("/t/" + id).body)
	if file == "" {
		t.Fatal("no file link")
	}
	admin.must(admin.get(file), 200)

	guest := e.client()
	for _, p := range []string{"/", "/b/b", "/b/b/catalog", "/b/b/archive", "/t/" + id, "/p/" + id, "/p/" + id + "/preview",
		"/u/sef", file, file + "?thumb", "/rules", "/settings", "/mod/users", "/mod/invites", "/admin/instance", "/admin/boards", "/neexistuje"} {
		r := guest.must(guest.get(p), 303)
		if !strings.HasPrefix(r.location, "/login") {
			t.Errorf("%s leads to %q", p, r.location)
		}
		if strings.Contains(r.body, "TAJNY") {
			t.Errorf("%s leaks content", p)
		}
	}
	for _, p := range []string{"/b/b", "/t/" + id, "/p/" + id + "/delete", "/t/" + id + "/delete", "/admin/instance"} {
		guest.must(guest.post(p, "body", "x"), 303)
	}
	if n := strings.Count(admin.get("/t/"+id).body, "<article"); n != 1 {
		t.Errorf("%d posts after requests without login", n)
	}
	if r := admin.get(file); !strings.Contains(r.header.Get("Cache-Control"), "no-cache") {
		t.Error("files must be revalidated")
	}
}

func TestThreadsQuotesCatalogArchive(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.board("b", "2")
	user := admin.member("pepa", store.RoleUser)

	op := user.thread("b", "subject", "Kachny", "body", "první <script>alert(1)</script>", "@image", picture(900, 600))
	r1 := admin.reply(op, "body", ">>"+op+"\n>zelený text\n>>999999")
	page := user.get("/t/" + op).body
	contains(t, page, "&lt;script&gt;alert(1)", `src="/file/`, `<span class="green">&gt;zelený text</span>`,
		`<a class="quote" data-post="`+op+`" href="#p`+op+`">&gt;&gt;`+op+` (OP)</a>`, `<span class="quote dead">&gt;&gt;999999</span>`)
	if strings.Contains(page, "<script>alert") || strings.Contains(page, "tajne-jmeno-souboru") {
		t.Error("unescaped content or the original file name is shown")
	}
	contains(t, article(t, page, op), `class="quote back" data-post="`+r1+`"`)
	contains(t, user.must(user.get("/p/"+r1+"/preview"), 200).body, "zelený text")
	if l := user.get("/p/" + r1).location; l != "/t/"+op+"#p"+r1 {
		t.Errorf("post link leads to %q", l)
	}
	contains(t, user.get("/b/b/catalog").body, "Kachny", "1 odpověď", "?thumb")
	user.must(user.post("/t/"+op, "body", "  "), 422)
	user.must(user.post("/b/neni", "body", "x"), 404)

	// The third and fourth thread push out the least recently bumped ones.
	e.setClock(e.clock.Add(time.Minute))
	second := user.thread("b", "body", "druhý")
	e.setClock(e.clock.Add(time.Minute))
	user.reply(op, "body", "bump")
	e.setClock(e.clock.Add(time.Minute))
	third := user.thread("b", "body", "třetí")
	contains(t, user.get("/b/b/archive").body, `href="/t/`+second+`"`)
	contains(t, user.get("/b/b").body, `href="/t/`+op+`"`, `href="/t/`+third+`"`)
	contains(t, user.must(user.get("/t/"+second), 200).body, "v archivu", "druhý")
	for _, c := range []*client{user, admin} {
		c.must(c.post("/t/"+second, "body", "pozdě"), 403)
	}
}

func TestModeration(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.board("b", "10")
	mod, a, b := admin.member("moda", store.RoleMod), admin.member("pepa", store.RoleUser), admin.member("jana", store.RoleUser)
	op := a.thread("b", "body", "thread")
	reply := b.reply(op, "body", "odpověď", "@image", picture(20, 20))
	file := regexp.MustCompile(`/file/[\w-]{32}`).FindString(article(t, a.get("/t/"+op).body, reply))

	a.must(a.post("/p/"+reply+"/delete"), 403)
	for _, p := range []string{"/t/" + op + "/lock", "/t/" + op + "/delete", "/mod/invites", "/admin/instance"} {
		a.must(a.post(p), 403)
	}
	mod.must(mod.post("/admin/instance"), 403)
	mod.must(mod.get("/admin/boards"), 403)
	mod.must(mod.post(fmt.Sprintf("/admin/users/%d/role", e.userID("moda")), "role", "admin"), 403)

	mod.must(mod.post("/t/"+op+"/lock", "locked", "1"), 303)
	contains(t, a.get("/t/"+op).body, "zamčený")
	a.must(a.post("/t/"+op, "body", "x"), 403)
	mod.must(mod.post("/t/"+op+"/lock", "locked", "0"), 303)
	a.reply(op, "body", "zase jde psát")

	mod.must(mod.post("/p/"+reply+"/delete"), 303)
	if strings.Contains(a.get("/t/"+op).body, `id="p`+reply+`"`) {
		t.Error("deleted post is still there")
	}
	a.must(a.get(file), 404)
	if m, _ := filepath.Glob(filepath.Join("uploads", "*", "*")); len(m) != 0 {
		t.Error("files outside the data directory")
	}

	// The author of a thread empties the first post, others' replies stay.
	a.must(a.post("/p/"+op+"/delete"), 303)
	page := a.get("/t/" + op).body
	contains(t, page, "Post je smazaný", "zase jde psát")
	if strings.Contains(article(t, page, op), "pepa</a>") {
		t.Error("emptied post still names its author")
	}
	next := a.reply(op, "body", "další")
	if next <= reply {
		t.Error("post number was reused")
	}
	mod.must(mod.post("/t/"+op+"/delete"), 303)
	a.must(a.get("/t/"+op), 404)

	// A ban ends the running session at once.
	ban := func(name string) string { return fmt.Sprintf("/mod/users/%d/ban", e.userID(name)) }
	mod.must(mod.post(ban("sef"), "days", "0"), 403)
	mod.must(mod.post(ban("moda"), "days", "0"), 403)
	a.must(a.post(ban("jana"), "days", "0"), 403)
	mod.must(mod.post(ban("pepa"), "days", "7", "reason", "řízek"), 303)
	if l := a.get("/b/b").location; !strings.HasPrefix(l, "/login") {
		t.Errorf("banned user still has a session (%q)", l)
	}
	contains(t, a.must(a.post("/login", "name", "pepa", "password", pw), 403).body, "řízek")
	e.setClock(e.clock.AddDate(0, 0, 8))
	a.must(a.post("/login", "name", "pepa", "password", pw), 303)
	mod.must(mod.post(ban("pepa"), "days", "0"), 303)
	mod.must(mod.post(strings.Replace(ban("pepa"), "ban", "unban", 1)), 303)
	a.login()

	contains(t, admin.must(admin.post(fmt.Sprintf("/admin/users/%d/role", e.userID("sef")), "role", "user"), 422).body, "aspoň jednoho admina")
}

// The heart of the anonymity promise: for a user and a moderator, a site where
// Alice wrote the anonymous posts must look exactly like one where Bob did.
func TestAnonymousAuthorIsHidden(t *testing.T) {
	t.Parallel()
	type world struct {
		*env
		admin, mod, alice, bob, viewer *client
		first, second, reply           string
	}
	now := time.Now()
	build := func(secretive string) world {
		e := newEnv(t)
		e.setClock(now) // the statistics would differ when the hour strikes in between
		w := world{env: e, admin: e.setup()}
		w.admin.board("b", "10")
		w.mod = w.admin.member("moda", store.RoleMod)
		w.alice = w.admin.member("alice", store.RoleUser)
		w.bob = w.admin.member("bob", store.RoleUser)
		w.viewer = w.admin.member("divak", store.RoleUser)
		// An avatar must not give anyone away either.
		for _, c := range []*client{w.alice, w.bob} {
			c.must(c.post("/settings", "bio", "bio "+c.name, "accent_default", "1", "@avatar", picture(64, 64)), 303)
		}
		author := map[string]*client{"alice": w.alice, "bob": w.bob}[secretive]
		w.alice.thread("b", "body", "alice pod jménem", "as", "name")
		w.bob.thread("b", "body", "bob pod jménem", "as", "name")
		w.first = author.thread("b", "body", "anonymní thread", "as", "anon", "@image", picture(64, 64))
		w.reply = author.reply(w.first, "body", "anonymní odpověď", "as", "anon")
		w.viewer.reply(w.first, "body", ">>"+w.reply, "as", "anon")
		w.second = w.viewer.thread("b", "body", "jiný thread", "as", "anon")
		author.reply(w.second, "body", "jiná anonymní odpověď", "as", "anon")
		// Only the count of reactions may show, not that the author is in it.
		author.must(author.post("/p/"+w.reply+"/react", "add", "1"), 303)
		w.viewer.must(w.viewer.post("/p/"+w.reply+"/react", "add", "1"), 303)
		// One of these is a report of one's own post in one of the worlds.
		w.alice.must(w.alice.post("/p/"+w.reply+"/report", "reason", "první"), 303)
		w.bob.must(w.bob.post("/p/"+w.first+"/report", "reason", "druhý"), 303)
		author.must(author.post("/p/"+w.first+"/react", "add", "2"), 303)
		return w
	}
	// Everything random or time-dependent is masked before comparing.
	mask := func(s string) string {
		if strings.HasPrefix(s, "{") { // /feed/more: nothing but the HTML and the cursor
			var m map[string]string
			if err := json.Unmarshal([]byte(s), &m); err != nil || len(m) != 2 || m["next"] == "" {
				t.Fatalf("%v in %s", err, s)
			}
			s = m["html"]
		}
		for _, re := range []string{`/file/[\w-]{32}`, `value="[\w-]{32}"`, `<time.*?</time>`, `/invite/[\w-]+`,
			`data-csrf="[\w-]{32}"`, `data-next="[\w-]+"`, `cursor=[\w-]+`, `data-key="[\w-]{87}"`} {
			s = regexp.MustCompile(re).ReplaceAllString(s, "*")
		}
		return s
	}
	wa, wb := build("alice"), build("bob")
	for _, w := range []world{wa, wb} {
		w.app.seed = func() uint64 { return 7 }
	}

	paths := []string{"/", "/b/b", "/b/b/catalog", "/b/b/archive", "/u/alice", "/u/bob", "/u/divak", "/rules",
		"/t/" + wa.first, "/t/" + wa.second, "/p/" + wa.first + "/preview", "/p/" + wa.reply + "/preview", "/p/" + wa.reply,
		"/p/" + wa.reply + "/react", "/p/" + wa.first + "/react", "/new?board=b", "/search", "/search?q=anonymni", "/search?q=alice", "/search?q=bob",
		"/feed", "/feed/more", "/p/" + wa.reply + "/reply", "/p/" + wa.reply + "/report", "/people?q=", "/people?q=b"}
	modPaths := append([]string{"/mod/users", "/mod/invites", "/mod", "/mod/reports",
		"/mod/stats", "/mod/stats?period=7", "/mod/stats?period=365", "/mod/stats?period=all"}, paths...)
	for _, role := range []struct {
		name  string
		a, b  *client
		paths []string
	}{{"user", wa.viewer, wb.viewer, paths}, {"moderator", wa.mod, wb.mod, modPaths}} {
		for _, p := range role.paths {
			ra, rb := role.a.get(p), role.b.get(p)
			if ra.code >= 400 {
				t.Fatalf("%s %s: status %d", role.name, p, ra.code)
			}
			if ra.location != rb.location {
				t.Errorf("%s %s: redirect depends on the author", role.name, p)
			}
			if x, y := mask(ra.body), mask(rb.body); x != y {
				t.Errorf("%s %s: page depends on the anonymous author\n%s", role.name, p, firstDifference(x, y))
			}
			for h := range ra.header {
				if h != "Date" && h != "Content-Length" && ra.header.Get(h) != rb.header.Get(h) {
					t.Errorf("%s %s: header %s depends on the author", role.name, p, h)
				}
			}
		}
	}

	// Actions a moderator can take on the post give nothing away either.
	for _, w := range []world{wa, wb} {
		r := w.mod.must(w.mod.post("/p/"+w.reply+"/delete"), 303)
		if r.location != "/t/"+w.first+"?ok=deleted" {
			t.Errorf("redirect after deletion: %q", r.location)
		}
		// Named posts only: one each, whoever wrote the anonymous ones.
		for _, name := range []string{"alice", "bob"} {
			page := w.mod.get("/u/" + name).body
			contains(t, page, "1 post pod jménem", name+" pod jménem")
			if strings.Contains(page, "anonymní thread") || strings.Contains(page, "anonymní odpověď") {
				t.Errorf("profile of %s shows an anonymous post", name)
			}
		}
	}

	contains(t, article(t, wa.admin.get("/t/"+wa.first).body, wa.first), "Anonymní kachna 1", `href="/u/alice"`)
	contains(t, article(t, wb.admin.get("/t/"+wb.first).body, wb.first), "Anonymní kachna 1", `href="/u/bob"`)
	contains(t, wa.admin.get("/p/"+wa.first+"/preview").body, `href="/u/alice"`)
}

func firstDifference(a, b string) string {
	la, lb := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := range min(len(la), len(lb)) {
		if la[i] != lb[i] {
			return la[i] + "\n--- vs\n" + lb[i]
		}
	}
	return "different length"
}

func TestAnonymousNumbers(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.board("b", "10")
	a, b := admin.member("alice", store.RoleUser), admin.member("bob", store.RoleUser)
	number := func(thread, post string) string {
		m := regexp.MustCompile(`Anonymní kachna (\d+)<`).FindStringSubmatch(article(t, b.get("/t/"+thread).body, post))
		if m == nil {
			t.Fatalf("post %s is not anonymous", post)
		}
		return m[1]
	}

	one := a.thread("b", "body", "1", "as", "anon")
	b1 := b.reply(one, "body", "2", "as", "anon")
	named := a.reply(one, "body", "3", "as", "name")
	a2 := a.reply(one, "body", "4", "as", "anon")
	b2 := b.reply(one, "body", "5", "as", "anon")
	if number(one, one) != "1" || number(one, a2) != "1" || number(one, b1) != "2" || number(one, b2) != "2" {
		t.Error("the number is not stable within a thread")
	}
	if strings.Contains(article(t, b.get("/t/"+one).body, named), "kachna") {
		t.Error("named post looks anonymous")
	}
	// The other way round in another thread: the number follows the order of
	// arrival there and not the person.
	two := b.thread("b", "body", "1", "as", "anon")
	a3 := a.reply(two, "body", "2", "as", "anon")
	if number(two, two) != "1" || number(two, a3) != "2" {
		t.Error("the number is tied to a person across threads")
	}
	// Deleting everything does not hand the number to somebody else.
	b.must(b.post("/p/"+b1+"/delete"), 303)
	b.must(b.post("/p/"+b2+"/delete"), 303)
	c := admin.member("cyril", store.RoleUser)
	if n := number(one, c.reply(one, "body", "6", "as", "anon")); n != "3" {
		t.Errorf("number %s was handed out again", n)
	}

	// Default choice from the settings.
	a.must(a.post("/settings", "post_as", "anon", "accent_default", "1"), 303)
	if number(one, a.reply(one, "body", "bez volby")) != "1" {
		t.Error("default anonymity ignored")
	}
}

func TestSettings(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.must(admin.post("/admin/instance", "name", "Kvákal", "anon_name", "Někdo", "accent", "#ff0000", "theme", "dark", "lang", "en", "rules", "pravidlo <b>"), 303)
	page := admin.get("/").body
	contains(t, page, "Kvákal</title>", `data-theme="dark"`, `lang="en"`, "/accent/ff0000")
	lacks(t, page, `class="mark"`)
	if strings.Contains(strings.ReplaceAll(page, "kachana", ""), "Kachana") {
		t.Error("the old name is still on the page")
	}
	contains(t, admin.get("/rules").body, "pravidlo &lt;b&gt;")
	contains(t, e.client().get("/login").body, "Kvákal")

	admin.must(admin.post("/settings", "accent", "#00ff00", "theme", "light", "lang", "cs", "bio", "x"), 303)
	contains(t, admin.get("/").body, `data-theme="light"`, `lang="cs"`, "/accent/00ff00")
	admin.must(admin.post("/settings", "accent", "red;}", "theme", "light"), 400)
	admin.must(admin.post("/settings", "accent_default", "1", "@avatar", "<svg xmlns='http://www.w3.org/2000/svg'/>"), 422)

	// Changing the password logs out the other devices.
	phone := e.client()
	phone.name = "sef"
	phone.login()
	admin.must(admin.post("/settings/password", "current", "spatne-heslo", "password", "noveheslo1", "password2", "noveheslo1"), 422)
	admin.must(admin.post("/settings/password", "current", pw, "password", "noveheslo1", "password2", "noveheslo1"), 303)
	admin.must(admin.get("/"), 200)
	phone.must(phone.get("/"), 303)
}

func TestPasswordLink(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	user := admin.member("pepa", store.RoleUser)
	r := admin.must(admin.post(fmt.Sprintf("/admin/users/%d/password", e.userID("pepa"))), 200)
	link := regexp.MustCompile(`/password/[\w-]{32}`).FindString(r.body)
	guest := e.client()
	guest.must(guest.get(link), 200)
	guest.must(guest.post(link, "password", "uplnenove", "password2", "uplnenove"), 303)
	guest.must(guest.post(link, "password", "podruhe123", "password2", "podruhe123"), 404)
	user.must(user.get("/"), 303)
	guest.must(guest.post("/login", "name", "pepa", "password", "uplnenove"), 303)
}

func TestRequestProtection(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.board("b", "10")

	good := admin.csrf
	admin.csrf = "spatny"
	admin.must(admin.post("/b/b", "body", "x"), 403)
	admin.csrf = good

	req, _ := http.NewRequest("POST", e.srv.URL+"/login", strings.NewReader("name=sef&password="+pw))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "https://evil.example")
	guest := e.client()
	guest.must(guest.do(req), 403)

	r := admin.get("/")
	contains(t, r.header.Get("Content-Security-Policy"), "default-src 'none'", "script-src 'self'")

	res, err := http.PostForm(e.srv.URL+"/login", url.Values{"name": {"sef"}, "password": {"x"}})
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	for i := range loginsPerUserIP + 2 {
		r = guest.post("/login", "name", "sef", "password", "spatne-heslo")
		if i == 0 && r.code != 401 {
			t.Fatalf("wrong password: %d", r.code)
		}
	}
	guest.must(r, 429)
	guest.must(guest.post("/login", "name", "sef", "password", pw), 429)
	e.setClock(e.clock.Add(16 * time.Minute))
	if l := guest.must(guest.post("/login", "name", "sef", "password", pw, "next", "//evil.example"), 303).location; l != "/" {
		t.Errorf("open redirect to %q", l)
	}
}

func TestCookieFollowsPublicURL(t *testing.T) {
	t.Parallel()
	for _, scheme := range []string{"http", "https"} {
		st, err := store.Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		app, err := New(st, &config.Config{Port: 8080, PublicURL: &url.URL{Scheme: scheme, Host: "x.test"}}, log.New(io.Discard, "", 0))
		if err != nil {
			t.Fatal(err)
		}
		u, _ := url.Parse(app.SetupURL())
		if u.Scheme != scheme || u.Host != "x.test" {
			t.Errorf("setup link %s", u)
		}
		r := httptest.NewRequest("POST", u.RequestURI(), strings.NewReader("name=sef&password="+pw+"&password2="+pw))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("X-Forwarded-Proto", "https")
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		c := w.Result().Cookies()
		if len(c) != 1 || !c[0].HttpOnly || c[0].SameSite != http.SameSiteLaxMode || c[0].Secure != (scheme == "https") {
			t.Errorf("%s: cookie %v", scheme, c)
		}
	}
}

func TestClientIP(t *testing.T) {
	t.Parallel()
	s := &Server{cfg: &config.Config{TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}}}
	for _, c := range []struct{ remote, xff, want string }{
		{"203.0.113.5:1", "1.2.3.4", "203.0.113.5"},
		{"10.0.0.1:1", "1.2.3.4", "1.2.3.4"},
		{"10.0.0.1:1", "6.6.6.6, 1.2.3.4, 10.0.0.2", "1.2.3.4"},
		{"10.0.0.1:1", "", "10.0.0.1"},
		{"[2001:db8::1]:1", "", "2001:db8::/64"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		r.Header.Set("X-Forwarded-For", c.xff)
		if got := s.clientIP(r); got != c.want {
			t.Errorf("%+v: got %s", c, got)
		}
	}
}

func TestAccentIsReadable(t *testing.T) {
	t.Parallel()
	value := func(vars, name string) rgb {
		_, v, _ := strings.Cut(vars, "--"+name+":")
		return parseHex(v[:7])
	}
	for _, bg := range []string{lightBG, darkBG} {
		for _, c := range []string{"#000000", "#ffffff", "#ffff00", "#0000ff", "#e5b800", "#808080", "#ff00ff"} {
			vars := accentVars(c, bg)
			if a, b := contrast(value(vars, "accent"), parseHex(bg)), contrast(value(vars, "fill"), value(vars, "on-fill")); a < 4.5 || b < 4.5 {
				t.Errorf("%s on %s: text %.2f, button %.2f", c, bg, a, b)
			}
		}
	}
	for _, bg := range []string{"#ffffff", "#0a0a0a"} {
		for _, c := range []string{"#000000", "#ffffff", "#ffff00", "#0000ff", "#0e9f6e", "#808080", "#ff00ff"} {
			if got := contrast(readable(parseHex(c), parseHex(bg)), parseHex(bg)); got < 4.5 {
				t.Errorf("%s on %s: contrast %.2f", c, bg, got)
			}
		}
	}
}
