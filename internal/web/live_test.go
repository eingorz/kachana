package web

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/eingorz/kachana/internal/store"
)

type event struct {
	name, id string
	liveUpdate
}

type stream struct {
	c      *client
	events chan event // closed at the end of the connection
}

func (c *client) rev(thread string) string {
	c.t.Helper()
	m := regexp.MustCompile(`data-rev="(\d+)"`).FindStringSubmatch(c.get("/t/" + thread).body)
	if m == nil {
		c.t.Fatal("no rev on the page")
	}
	return m[1]
}

// watch opens the stream as a browser that has just loaded the page.
func (c *client) watch(thread string) *stream {
	c.t.Helper()
	return c.watchFrom(thread, c.rev(thread), "")
}

func (c *client) watchFrom(thread, rev, last string) *stream {
	c.t.Helper()
	req, _ := http.NewRequestWithContext(c.t.Context(), "GET", c.srv.URL+"/t/"+thread+"/live?rev="+rev, nil)
	if last != "" {
		req.Header.Set("Last-Event-ID", last)
	}
	r, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	if r.StatusCode != 200 || r.Header.Get("Content-Type") != "text/event-stream" {
		c.t.Fatalf("stream: %s %s", r.Status, r.Header.Get("Content-Type"))
	}
	s := &stream{c, make(chan event, 100)}
	ready := make(chan struct{})
	go func() {
		defer r.Body.Close()
		defer close(s.events)
		in := bufio.NewReader(r.Body)
		e, first := event{}, true
		for {
			line, err := in.ReadString('\n')
			if err != nil {
				return
			}
			if first {
				close(ready)
				first = false
			}
			key, value, _ := strings.Cut(strings.TrimSuffix(line, "\n"), ":")
			switch value = strings.TrimPrefix(value, " "); {
			case line == "\n":
				if e.id != "" || e.name != "" {
					s.events <- e
				}
				e = event{}
			case key == "event":
				e.name = value
			case key == "id":
				e.id = value
			case key == "data" && value != "":
				if err := json.Unmarshal([]byte(value), &e.liveUpdate); err != nil {
					c.t.Errorf("data: %v", err)
				}
			}
		}
	}()
	select {
	case <-ready:
	case <-time.After(5 * time.Second):
		c.t.Fatal("the stream did not start")
	}
	return s
}

func (s *stream) next() event {
	s.c.t.Helper()
	select {
	case e, ok := <-s.events:
		if !ok {
			s.c.t.Fatalf("%s: the stream ended", s.c.name)
		}
		return e
	case <-time.After(5 * time.Second):
		s.c.t.Fatalf("%s: nothing arrived", s.c.name)
	}
	return event{}
}

func (s *stream) quiet() {
	s.c.t.Helper()
	select {
	case e, ok := <-s.events:
		s.c.t.Errorf("%s: unexpected %+v, open %v", s.c.name, e, ok)
	case <-time.After(80 * time.Millisecond):
	}
}

// ended expects the final event and the end of the connection.
func (s *stream) ended() {
	s.c.t.Helper()
	if e := s.next(); e.name != "end" || len(e.Posts) != 0 {
		s.c.t.Errorf("%s: %+v instead of the end", s.c.name, e)
	}
	select {
	case e, ok := <-s.events:
		if ok {
			s.c.t.Errorf("%s: %+v after the end", s.c.name, e)
		}
	case <-time.After(5 * time.Second):
		s.c.t.Errorf("%s: still connected", s.c.name)
	}
}

// What a stream sends has to be, letter by letter, what the same person gets
// by loading the page.
func TestLiveMatchesPage(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.board("b", "10")
	mod, a, b := admin.member("moda", store.RoleMod), admin.member("alice", store.RoleUser), admin.member("bob", store.RoleUser)
	op := a.thread("b", "body", "thread")
	other := a.thread("b", "body", "jiný")
	viewers := []*client{admin, mod, a, b}
	var streams []*stream
	for _, c := range viewers {
		streams = append(streams, c.watch(op))
	}
	check := func(what string, changed ...string) {
		t.Helper()
		for _, s := range streams {
			u := s.next()
			page := s.c.get("/t/" + op).body
			if len(u.Posts) != len(changed) {
				t.Errorf("%s: %s got %d posts, want %v", what, s.c.name, len(u.Posts), changed)
			}
			for i, p := range u.Posts {
				if i < len(changed) && fmt.Sprint(p.ID) != changed[i] {
					t.Errorf("%s: %s got post %d", what, s.c.name, p.ID)
				}
				if !strings.Contains(page, p.HTML) {
					t.Errorf("%s: the page of %s does not have\n%s", what, s.c.name, p.HTML)
				}
			}
			contains(t, page, u.Status, `<div id="thread-closed">`+u.Closed+`</div>`)
			if n := strings.Count(page, "<article"); n != len(u.IDs) {
				t.Errorf("%s: %d ids, %d posts on the page", what, len(u.IDs), n)
			}
		}
	}
	r1 := b.reply(op, "body", "odpověď :kachna: @alice", "@image", picture(30, 30))
	check("reply", r1)
	r2 := a.reply(op, "body", ">>"+r1, "as", "anon")
	check("quote", r1, r2) // the quoted post gets a backlink
	b.must(b.post("/p/"+r2+"/react", "add", "1"), 303)
	check("reaction", r2)
	b.must(b.post("/p/"+r2+"/react", "remove", "1"), 303)
	check("reaction taken back", r2)
	a.must(a.post("/p/"+r2+"/delete"), 303)
	check("deletion", r1)
	mod.must(mod.post("/t/"+op+"/lock", "locked", "1"), 303)
	check("lock", op, r1) // no quoting any more

	// Nothing from elsewhere.
	b.reply(other, "body", "jinde")
	for _, s := range streams {
		s.quiet()
	}
	mod.must(mod.post("/t/"+op+"/delete"), 303)
	for _, s := range streams {
		s.ended()
	}
}

func TestLiveCatchesUp(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.board("b", "10")
	op := admin.thread("b", "body", "thread")
	old := admin.rev(op)
	r1 := admin.reply(op, "body", "mezitím")
	// The page is older than the thread.
	u := admin.watchFrom(op, old, "").next()
	if len(u.Posts) != 2 || fmt.Sprint(u.Posts[1].ID) != r1 || u.id != admin.rev(op) {
		t.Errorf("%+v", u)
	}
	// Reconnected by the browser: the header says more than the address.
	admin.watchFrom(op, old, u.id).quiet()
	if u := admin.watchFrom(op, u.id, old).next(); len(u.Posts) != 2 {
		t.Errorf("%+v", u)
	}
	admin.must(admin.get("/t/999/live?rev=0"), 404)
	admin.must(admin.get("/t/"+op+"/live"), 400)
}

func TestLiveEndsWithTheLogin(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.board("b", "10")
	a, b, c := admin.member("alice", store.RoleUser), admin.member("bob", store.RoleUser), admin.member("carol", store.RoleUser)
	op := admin.thread("b", "body", "thread")

	guest := e.client()
	if l := guest.must(guest.get("/t/"+op+"/live?rev=0"), 303).location; !strings.HasPrefix(l, "/login") {
		t.Errorf("guest goes to %q", l)
	}

	phone := e.client()
	phone.name = "alice"
	phone.login()
	sa, sp, sb, sc := a.watch(op), phone.watch(op), b.watch(op), c.watch(op)
	a.must(a.post("/logout"), 303)
	sa.ended()
	sp.quiet() // the other device stays
	admin.must(admin.post(fmt.Sprintf("/mod/users/%d/ban", e.userID("bob")), "days", "0"), 303)
	sb.ended()
	admin.reply(op, "body", "už to nevidí")
	sp.next()
	sc.next()
	c.must(c.post("/settings/password", "current", pw, "password", "noveheslo1", "password2", "noveheslo1"), 303)
	sc.ended()

	for range streamsPerUser - 1 {
		phone.watch(op)
	}
	phone.must(phone.get("/t/"+op+"/live?rev=0"), 429)
	e.app.EndStreams()
	select {
	case _, ok := <-sp.events:
		if ok {
			t.Error("an event at shutdown")
		}
	case <-time.After(5 * time.Second):
		t.Error("the stream blocks the shutdown")
	}
}

// For everyone but an admin the stream is the same whoever wrote the
// anonymous posts and reacted.
func TestLiveHidesAnonymousAuthor(t *testing.T) {
	t.Parallel()
	mask := regexp.MustCompile(`/file/[\w-]{32}|value="[\w-]{32}"|<time.*?</time>`)
	run := func(secretive string) map[string]string {
		e := newEnv(t)
		admin := e.setup()
		admin.board("b", "10")
		mod := admin.member("moda", store.RoleMod)
		people := map[string]*client{"alice": admin.member("alice", store.RoleUser), "bob": admin.member("bob", store.RoleUser)}
		viewer := admin.member("divak", store.RoleUser)
		for _, c := range people {
			c.must(c.post("/settings", "accent_default", "1", "@avatar", picture(64, 64)), 303)
		}
		author := people[secretive]
		op := viewer.thread("b", "body", "thread")
		streams := map[string]*stream{"moda": mod.watch(op), "divak": viewer.watch(op), "sef": admin.watch(op)}
		out := map[string]string{}
		collect := func() {
			t.Helper()
			for name, s := range streams {
				out[name] += mask.ReplaceAllString(fmt.Sprintf("%+v\n", s.next()), "*")
			}
		}
		r1 := author.reply(op, "body", "tajné", "as", "anon", "@image", picture(20, 20))
		collect()
		author.must(author.post("/p/"+r1+"/react", "add", "3"), 303)
		collect()
		r2 := author.reply(op, "body", ">>"+r1+" @moda", "as", "anon")
		collect()
		author.must(author.post("/p/"+r2+"/delete"), 303)
		collect()
		return out
	}
	a, b := run("alice"), run("bob")
	for _, name := range []string{"moda", "divak"} {
		if a[name] != b[name] {
			t.Errorf("%s: %s", name, firstDifference(a[name], b[name]))
		}
		if strings.Contains(a[name], "alice") || strings.Contains(b[name], "bob") {
			t.Errorf("%s sees the author", name)
		}
	}
	contains(t, a["sef"], `href="/u/alice"`)
	contains(t, b["sef"], `href="/u/bob"`)
}

// What changes nothing wakes nobody up, and of a long thread only what changed
// is rendered.
func TestLiveDoesNotRepeatItself(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.board("b", "10")
	a := admin.member("alice", store.RoleUser)
	op := a.thread("b", "body", "thread")
	first := a.reply(op, "body", "první")
	rev := a.rev(op)
	a.must(a.post("/p/"+first+"/react", "remove", "1"), 303)
	admin.must(admin.post("/t/"+op+"/lock", "locked", "0"), 303)
	admin.must(admin.post("/t/999/lock", "locked", "1"), 404)
	if now := a.rev(op); now != rev {
		t.Errorf("rev %s became %s without a change", rev, now)
	}
	a.must(a.post("/p/"+first+"/react", "add", "1"), 303)
	rev = a.rev(op)
	a.must(a.post("/p/"+first+"/react", "add", "1"), 303)
	if now := a.rev(op); now != rev {
		t.Error("the same reaction twice counts as a change")
	}

	ids := []int64{}
	for range 1500 {
		id, err := e.st.CreateReply(t.Context(), atoi(t, op), store.NewPost{UserID: e.userID("alice"), Body: ">>" + first + " text"})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	r := httptest.NewRequest("GET", "/", nil)
	u, _ := url.Parse(e.srv.URL)
	for _, c := range a.http.Jar.Cookies(u) {
		r.AddCookie(c)
	}
	q := &request{Request: r, s: e.app}
	if err := q.authenticate(); err != nil {
		t.Fatal(err)
	}
	var shown liveShown
	if _, up, err := q.liveState(atoi(t, op), &shown, 0); err != nil || len(up.Posts) != 1502 {
		t.Fatal(len(up.Posts), err)
	}
	// A post rendered again would not match this any more.
	for _, id := range ids {
		p := shown.posts[id]
		p.html = [32]byte{1}
		shown.posts[id] = p
	}
	last := fmt.Sprint(ids[len(ids)-1])
	a.must(a.post("/p/"+last+"/react", "add", "1"), 303)
	if _, up, err := q.liveState(atoi(t, op), &shown, 0); err != nil || len(up.Posts) != 1 || fmt.Sprint(up.Posts[0].ID) != last {
		t.Errorf("%d posts rendered, %v", len(up.Posts), err)
	}

	// Quick changes of a long thread arrive together.
	s := a.watch(op)
	for i := range 40 {
		a.must(a.post("/p/"+last+"/react", []string{"remove", "add"}[i%2], "1"), 303)
		time.Sleep(15 * time.Millisecond)
	}
	final, events := a.rev(op), 0
	for {
		events++
		if ev := s.next(); ev.id == final {
			break
		}
	}
	if events > 6 {
		t.Errorf("%d updates for 40 quick changes", events)
	}
}
