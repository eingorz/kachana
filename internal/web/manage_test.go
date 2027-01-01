package web

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/eingorz/kachana/internal/i18n"
	"github.com/eingorz/kachana/internal/store"
)

func TestManageByRole(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.board("b", "10")
	mod, user := admin.member("moda", store.RoleMod), admin.member("pepa", store.RoleUser)
	id := user.thread("b", "body", "x")
	e.app.Release = "9.8.7"
	e.app.LastBackup = func() (time.Time, int64, error) { return time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC), 5 << 20, nil }

	shared := []string{"/mod", "/mod/stats", "/mod/reports", "/mod/users", "/mod/invites"}
	only := []string{"/admin/boards", "/admin/reactions", "/admin/instance", "/admin/log"}
	posts := []string{"/admin/boards", "/admin/categories", "/admin/reactions", "/admin/instance", "/admin/instance/css",
		"/admin/boards/1/delete", "/admin/categories/1/delete", fmt.Sprintf("/admin/users/%d/role", e.userID("pepa")),
		fmt.Sprintf("/admin/users/%d/password", e.userID("pepa"))}
	for _, p := range append(shared, only...) {
		user.must(user.get(p), 403)
		body := admin.must(admin.get(p), 200).body
		contains(t, body, `<a href="`+p+`" aria-current="page">`)
		for _, tab := range append(shared, only...) {
			contains(t, body, `<a href="`+tab+`"`)
		}
	}
	for _, p := range shared {
		body := mod.must(mod.get(p), 200).body
		if strings.Contains(body, `href="/admin/`) {
			t.Errorf("%s offers a moderator pages of the admin", p)
		}
	}
	for _, p := range only {
		mod.must(mod.get(p), 403)
	}
	for _, p := range posts {
		mod.must(mod.post(p), 403)
		user.must(user.post(p), 403)
	}
	user.must(user.post("/mod/reports/"+id+"/close", "last", "9"), 403)
	if strings.Contains(user.get("/").body, `href="/mod`) {
		t.Error("a user is offered the administration")
	}
	if n := strings.Count(mod.get("/").body, `href="/mod`); n != 2 { // the menu of the top bar and of the phone
		t.Errorf("%d links in the menus", n)
	}

	server := []string{"9.8.7", "3. 2. 2026", "5.0 MB", "Volné místo", "Verze", "záloha", "Databáze"}
	contains(t, admin.get("/mod").body, server...)
	body := mod.get("/mod").body
	contains(t, body, "<dt>Lidé</dt><dd>3</dd>", "<dt>Posty</dt><dd>1</dd>")
	lacks(t, body, server...)

	e.app.LastBackup = func() (time.Time, int64, error) { return time.Time{}, 0, nil }
	contains(t, admin.get("/mod").body, "v datové složce žádná není")
	e.app.LastBackup = func() (time.Time, int64, error) { return time.Time{}, 0, fmt.Errorf("TAJNACESTA") }
	body = admin.get("/mod").body
	contains(t, body, "<dt>Poslední záloha</dt><dd>nejde zjistit")
	lacks(t, body, "TAJNACESTA")
}

func TestReportToDeletion(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.board("b", "10")
	mod, a, b := admin.member("moda", store.RoleMod), admin.member("pepa", store.RoleUser), admin.member("jana", store.RoleUser)
	op := a.thread("b", "subject", "Kachny", "body", "thread")
	bad := a.reply(op, "body", "SPATNYPOST", "as", "anon")

	contains(t, article(t, b.get("/t/"+op).body, bad), `href="/p/`+bad+`/report"`)
	b.must(b.get("/p/"+bad+"/report"), 200)
	b.must(b.post("/p/"+bad+"/report", "reason", "  "), 422)
	b.must(b.post("/p/"+bad+"/report", "reason", strings.Repeat("á", 201)), 422)
	b.must(b.post("/p/999/report", "reason", "x"), 404)
	r := b.must(b.post("/p/"+bad+"/report", "reason", "SPROSTY <b>"), 303)
	if r.location != "/t/"+op+"?ok=reported#p"+bad {
		t.Error(r.location)
	}
	contains(t, b.get("/t/"+op+"?ok=reported").body, "Nahlášeno")
	contains(t, b.must(b.post("/p/"+bad+"/report", "reason", "podruhé"), 422).body, "už máš nahlášený")

	// The moderator sees the reason, the admin also who and about whom.
	page := mod.must(mod.get("/mod/reports"), 200).body
	contains(t, page, "SPATNYPOST", "SPROSTY &lt;b&gt;", "Anonymní kachna 1", "Nahlášené 1", "Správa (1)")
	lacks(t, page, "pepa", "jana")
	contains(t, admin.get("/mod/reports").body, `href="/u/jana"`, `href="/u/pepa"`)

	r = mod.must(mod.post("/p/"+bad+"/delete", "from", "reports"), 303)
	if r.location != "/mod/reports?ok=deleted" {
		t.Error(r.location)
	}
	contains(t, mod.get(r.location).body, "Nic nahlášeného")
	log := admin.get("/admin/log").body
	contains(t, log, "moda", "Smazání postu "+bad, "/b/")
	lacks(t, log, "SPATNYPOST", "SPROSTY", "pepa</")

	// Closing, and every other way a post can go away.
	again := func(c *client, id string) { c.must(c.post("/p/"+id+"/report", "reason", "důvod"), 303) }
	open := func(want int) {
		t.Helper()
		if n, err := e.st.OpenReports(t.Context()); n != want || err != nil {
			t.Errorf("%d open reports, want %d (%v)", n, want, err)
		}
	}
	fine := a.reply(op, "body", "v pořádku")
	again(b, fine)
	last := regexp.MustCompile(`name="last" value="(\d+)"`).FindStringSubmatch(mod.get("/mod/reports").body)[1]
	mod.must(mod.post("/mod/reports/"+fine+"/close", "last", last), 303)
	open(0)
	contains(t, admin.get("/admin/log").body, "Zavření nahlášení postu "+fine)
	mine := a.reply(op, "body", "smažu sám")
	again(b, mine)
	a.must(a.post("/p/"+mine+"/delete"), 303)
	open(0)
	again(b, op)
	a.must(a.post("/p/"+op+"/delete"), 303) // emptied, the replies stay
	open(0)
	b.must(b.get("/p/"+op+"/report"), 404)
	b.must(b.post("/p/"+op+"/report", "reason", "x"), 404)
	again(b, a.reply(op, "body", "v threadu"))
	r = mod.must(mod.post("/t/"+op+"/delete", "from", "reports"), 303)
	if r.location != "/mod/reports?ok=deleted" {
		t.Error(r.location)
	}
	open(0)
	lacks(t, admin.get("/admin/log").body, "Smazání postu "+mine, "Smazání postu "+op)

	// The frequency is limited, and only for the one who reports.
	flood := a.thread("b", "body", "0")
	code := 0
	for i := range reportsPerHour + 1 {
		if i%10 == 9 {
			e.setClock(e.clock.Add(2 * time.Minute)) // posts have a limit too
		}
		code = b.post("/p/"+a.reply(flood, "body", "x")+"/report", "reason", "x").code
	}
	if code != 429 {
		t.Errorf("status %d after too many reports", code)
	}
	again(a, flood)
}

// A site where Alice wrote the reported anonymous post must look the same to a
// moderator as one where Bob did, whoever reported it, and the one who reports
// must get the same answers.
func TestReportsHidePeople(t *testing.T) {
	t.Parallel()
	mask := regexp.MustCompile(`/file/[\w-]{32}|value="[\w-]{32}"|<time.*?</time>|/invite/[\w-]+|data-csrf="[\w-]{32}"|data-key="[\w-]{87}"`)
	blank := regexp.MustCompile(`\s*\n\s*`)
	var want []string
	now := time.Now()
	for _, c := range []struct{ author, reporter string }{{"alice", "alice"}, {"bob", "alice"}, {"alice", "bob"}, {"moda", "bob"}, {"sef", "moda"}} {
		e := newEnv(t)
		e.setClock(now) // the statistics would differ when the hour strikes in between
		admin := e.setup()
		admin.board("b", "10")
		mod := admin.member("moda", store.RoleMod)
		people := map[string]*client{"sef": admin, "moda": mod, "alice": admin.member("alice", store.RoleUser), "bob": admin.member("bob", store.RoleUser)}
		op := people["alice"].thread("b", "body", "pod jménem", "as", "name")
		post := people[c.author].reply(op, "body", "anonymně", "as", "anon")
		own := regexp.MustCompile(`<span class="tag">ty</span>`) // everybody knows their own posts
		var got []string
		add := func(what string, r response) {
			got = append(got, fmt.Sprintf("%s %d %s\n%s", what, r.code, r.location, blank.ReplaceAllString(own.ReplaceAllString(mask.ReplaceAllString(r.body, "*"), ""), "\n")))
		}
		by := people[c.reporter]
		sent := by.must(by.post("/p/"+post+"/report", "reason", "důvod"), 303)
		add("report", sent)
		if r := by.must(by.post("/p/"+post+"/report", "reason", "důvod"), 422); !strings.Contains(r.body, "už máš nahlášený") {
			t.Error("a second report was taken")
		}
		for _, p := range []string{"/mod", "/mod/stats", "/mod/reports", "/mod/users", "/mod/invites", "/t/" + op, "/p/" + post + "/report", "/u/alice", "/u/bob"} {
			add(p, mod.get(p))
		}
		reports := mod.get("/mod/reports").body
		_, reports, _ = strings.Cut(reports, `class="list reported"`)
		reports, _, _ = strings.Cut(reports, "</main>")
		for name := range people {
			if strings.Contains(reports, name) {
				t.Errorf("%+v: a moderator finds %s in the reports", c, name)
			}
		}
		for _, p := range []string{"/admin/log", "/admin/log?page=2"} {
			add(p, mod.must(mod.get(p), 403))
		}
		add("close", mod.post("/mod/reports/"+post+"/close", "last", "1"))
		add("delete", mod.post("/p/"+post+"/delete", "from", "reports"))
		add("gone", mod.post("/p/"+post+"/delete", "from", "reports"))
		if want == nil {
			want = got
			continue
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("%+v: differs\n%s", c, firstDifference(want[i], got[i]))
			}
		}
	}
}

func TestLogHasEverythingButSecrets(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.board("b", "10")
	mod, user := admin.member("moda", store.RoleMod), admin.member("pepa", store.RoleUser)
	id := user.thread("b", "body", "x")
	uid := e.userID("pepa")
	link := strings.TrimPrefix(mod.invite(), "/invite/")
	body := admin.must(admin.post(fmt.Sprintf("/admin/users/%d/password", uid)), 200).body
	pass := regexp.MustCompile(`/password/([\w-]{32})`).FindStringSubmatch(body)[1]
	for _, v := range []string{"1", "0", "0"} { // the last one changes nothing
		mod.must(mod.post("/t/"+id+"/lock", "locked", v), 303)
	}
	// Somebody pastes a link where it does not belong.
	mod.must(mod.post(fmt.Sprintf("/mod/users/%d/ban", uid), "days", "7", "reason", "řízek http://kachna.test:9000/password/"+pass), 303)
	mod.must(mod.post(fmt.Sprintf("/mod/users/%d/unban", uid)), 303)
	revoke := regexp.MustCompile(`/mod/invites/\d+/revoke`).FindString(admin.get("/mod/invites").body)
	mod.must(mod.post(revoke), 303)
	admin.must(admin.post("/admin/boards", "id", "1", "slug", "c", "name", "Board b", "category", "1", "position", "0", "thread_limit", "10"), 303)
	admin.must(admin.post("/admin/reactions", "id", "1", "name", "kvak", "position", "0"), 303)
	admin.must(admin.post("/admin/instance", "name", "Kvákal", "anon_name", "Někdo", "accent", "#e5b800", "theme", "dark", "lang", "cs", "rules", "TAJNAPRAVIDLA"), 303)
	admin.must(admin.post("/admin/instance/css", "css", "a{color:red}", "on", "1"), 303)
	admin.must(admin.post("/admin/instance/mascot", "use", "off"), 303)
	admin.must(admin.post("/admin/categories", "name", "Prázdná", "position", "1"), 303)
	admin.must(admin.post("/admin/categories/2/delete"), 303)
	admin.must(admin.post(fmt.Sprintf("/admin/users/%d/role", e.userID("moda")), "role", "user"), 303)

	log := admin.must(admin.get("/admin/log"), 200).body
	contains(t, log, "Nová pozvánka", "Odkaz na nové heslo pro pepa", "Zamčení threadu "+id, "Odemčení threadu "+id, "Ban pro pepa", "řízek",
		"Zrušení banu pro pepa", "Zrušení pozvánky", "Úprava boardu /c/", "/b/ → /c/", "Úprava reakce :kvak:", "Název instance, Pravidla",
		"Změna vlastního CSS", "Vypnutí maskota", "Nová kategorie Prázdná", "Smazání kategorie Prázdná", "Role uživatel pro moda", "Role moderátor pro moda", "Nový board /b/")
	lacks(t, log, link, pass, pw, "TAJNAPRAVIDLA", "/password/"+pass[:8])
	if n := strings.Count(log, "Odemčení threadu"); n != 1 {
		t.Errorf("%d entries for one change", n)
	}
	for _, l := range i18n.Langs {
		for _, a := range store.Actions {
			if key := "log." + string(a); i18n.T(l, key) == key {
				t.Errorf("%s has no text in %s", a, l)
			}
		}
	}
}

func TestPaletteLeadsToManage(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	mod, user := admin.member("moda", store.RoleMod), admin.member("pepa", store.RoleUser)
	page := admin.get("/search?q=sprava").body
	for _, s := range sections {
		contains(t, page, `class="found" href="`+s.Href+`"`)
	}
	page = mod.get("/search?q=sprava").body
	contains(t, page, `class="found" href="/mod/reports"`)
	lacks(t, page, `href="/admin/`)
	lacks(t, user.get("/search?q=sprava").body, `href="/mod`)
}
