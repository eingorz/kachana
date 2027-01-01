package web

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/eingorz/kachana/internal/store"
)

// find asks the way the palette does.
func (c *client) find(query string) string {
	c.t.Helper()
	return c.must(c.get("/search?q="+url.QueryEscape(query)), 200).body
}

func TestSearch(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.board("jidlo", "1")
	user := admin.member("pepa", store.RoleUser)
	old := user.thread("jidlo", "subject", "Příběh o řízku", "body", "dlouhá historie")
	reply := user.reply(old, "body", "žluťoučký KŮŇ <b>")
	plain := user.thread("jidlo", "body", "bez předmětu, zato s guláš%em")

	link := func(id string) string { return `href="/t/` + id + `"` }
	for q, want := range map[string]string{
		"RIZKU pribeh": link(old), // any order, archived too
		"řízk":         link(old),
		"historie":     link(old),
		"zlutoucky":    link(old + "#p" + reply),
		"kun":          link(old + "#p" + reply),
		"gulas%":       link(plain),
		">>" + reply:   link(old + "#p" + reply),
		"JÍDLO":        `href="/b/jidlo/catalog"`,
		"nastav":       `href="/settings"`,
	} {
		if !strings.Contains(user.find(q), want) {
			t.Errorf("%q does not find %s", q, want)
		}
	}
	for _, q := range []string{"rizek gulas", "gul_s", "%", "neexistuje' OR 1=1"} {
		if body := user.find(q); q != "%" && strings.Contains(body, `href="/t/`) || strings.Contains(body, link(old)) {
			t.Errorf("%q finds too much", q)
		}
	}
	if body := user.find("kun"); strings.Contains(body, "<b> ") || !strings.Contains(body, "&lt;b&gt;") {
		t.Error("the found text is not escaped")
	}
	contains(t, user.find(""), link(plain), `href="/new"`, `href="/feed"`)
	contains(t, user.get("/search?board=jidlo").body, `href="/new?board=jidlo"`)

	for _, p := range []string{"/mod/users", "/admin/instance"} {
		if strings.Contains(user.find(""), `class="found" href="`+p) || !strings.Contains(admin.find(""), `class="found" href="`+p) {
			t.Errorf("the command for %s is offered to the wrong people", p)
		}
	}
	if l := e.client().must(e.client().get("/search?q=rizek"), 303).location; !strings.HasPrefix(l, "/login") {
		t.Errorf("guest goes to %q", l)
	}

	user.must(user.post("/p/"+reply+"/delete"), 303)
	if strings.Contains(user.find("zlutoucky"), `href="/t/`) {
		t.Error("a deleted post is found")
	}
}

// Whatever is asked, the answer must not depend on who wrote the anonymous
// posts, and a name must not lead to them.
func TestSearchHidesAnonymousAuthor(t *testing.T) {
	t.Parallel()
	mask := regexp.MustCompile(`/file/[\w-]{32}|value="[\w-]{32}"|data-csrf="[\w-]{32}"|data-key="[\w-]{87}"|<time.*?</time>`)
	queries := []string{"", "alice", "bob", "ALICE tajny", "bob tajny", "tajny", "tajna odpoved", "anonymni", "kachna 1", "@alice", "1", "2", "3"}
	run := func(secretive string) map[string]string {
		e := newEnv(t)
		admin := e.setup()
		admin.board("b", "10")
		people := map[string]*client{"alice": admin.member("alice", store.RoleUser), "bob": admin.member("bob", store.RoleUser)}
		viewers := map[string]*client{"user": admin.member("divak", store.RoleUser), "moderator": admin.member("moda", store.RoleMod), "admin": admin}
		op := people[secretive].thread("b", "subject", "Tajný předmět", "body", "tajný thread", "as", "anon", "@image", picture(30, 30))
		people[secretive].reply(op, "body", "tajná odpověď", "as", "anon")
		out := map[string]string{}
		for who, c := range viewers {
			for _, q := range queries {
				r := c.find(q)
				key := fmt.Sprintf("%s %q", who, q)
				out[key] = mask.ReplaceAllString(r, "*")
				if named := strings.Contains(strings.ToLower(q), "alice") || q == "bob" || q == "bob tajny"; named && strings.Contains(r, `href="/t/`) {
					t.Errorf("%s leads to a thread", key)
				}
				page, _, _ := strings.Cut(r, `id="palette"`)
				if _, found, _ := strings.Cut(page, `class="results"`); strings.Contains(found, secretive) {
					t.Errorf("%s names the author", key)
				}
			}
		}
		if !strings.Contains(out[`user "tajna odpoved"`], `href="/t/`) {
			t.Error("the anonymous post is not found at all")
		}
		return out
	}
	a, b := run("alice"), run("bob")
	for key := range a {
		if a[key] != b[key] {
			t.Errorf("%s: %s", key, firstDifference(a[key], b[key]))
		}
	}
}

func TestIdentitySwitch(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.board("b", "10")
	admin.must(admin.post("/settings", "bio", "moje bio", "accent", "#00ff00", "theme", "light", "lang", "cs"), 303)
	if l := admin.must(admin.post("/settings/identity", "as", "anon", "next", "/b/b"), 303).location; l != "/b/b" {
		t.Errorf("returns to %q", l)
	}
	contains(t, admin.get("/settings").body, "moje bio", "/accent/00ff00", `data-theme="light"`, `value="anon" selected`)
	contains(t, admin.find("psat"), "Psát pod jménem")
	if l := admin.must(admin.post("/settings/identity", "as", "name", "next", "//evil.example"), 303).location; l != "/" {
		t.Errorf("open redirect to %q", l)
	}
	admin.must(admin.post("/settings/identity", "as", "kdokoliv"), 400)
}

func TestNewThreadPage(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	contains(t, admin.get("/new").body, "žádné boardy")
	admin.board("b", "10")
	admin.must(admin.post("/admin/boards", "slug", "c", "name", "Druhý", "category", "1", "position", "1", "thread_limit", "10"), 303)
	contains(t, admin.get("/new?board=c").body, `value="c" selected`)
	r := admin.must(admin.post("/new", "board", "c", "subject", "nadpis", "body", " "), 422)
	contains(t, r.body, `value="c" selected`, `value="nadpis"`)
	id := strings.TrimPrefix(admin.must(admin.post("/new", "board", "c", "body", "text", "@image", small), 303).location, "/t/")
	contains(t, admin.get("/b/c").body, `href="/t/`+id+`"`)
	admin.must(admin.post("/new", "board", "neni", "body", "text"), 404)
}
