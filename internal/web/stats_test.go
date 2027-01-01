package web

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/eingorz/kachana/internal/store"
)

// facts reads the numbers above the tables, table one of the tables.
func facts(body string) map[string]string {
	out := map[string]string{}
	for _, m := range regexp.MustCompile(`<dt>(.*?)</dt><dd>(.*?)</dd>`).FindAllStringSubmatch(body, -1) {
		out[m[1]] = strings.TrimSpace(regexp.MustCompile(`<[^>]*>`).ReplaceAllString(m[2], ""))
	}
	return out
}

func table(t *testing.T, body, title string) map[string]string {
	t.Helper()
	_, rest, ok := strings.Cut(body, "<h2>"+title+"</h2>")
	if !ok {
		t.Fatalf("no table %q", title)
	}
	rest, _, _ = strings.Cut(rest, "</table>")
	out := map[string]string{}
	tags := regexp.MustCompile(`<[^>]*>`)
	for _, m := range regexp.MustCompile(`<tr><th scope="row">(.*?)</th>(.*?)</tr>`).FindAllStringSubmatch(rest, -1) {
		cells := strings.Fields(tags.ReplaceAllString(m[2], " "))
		out[strings.TrimSpace(tags.ReplaceAllString(m[1], ""))] = strings.Join(cells, " ")
	}
	return out
}

func TestStatistics(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	noon := time.Date(2026, 6, 17, 12, 0, 0, 0, time.Local) // a Wednesday
	e.setClock(noon)
	admin := e.setup()
	admin.board("b", "50")
	admin.must(admin.post("/admin/boards", "slug", "hry", "name", "Hry", "category", "1", "position", "1", "thread_limit", "50"), 303)
	mod, a, b := admin.member("moda", store.RoleMod), admin.member("pepa", store.RoleUser), admin.member("jana", store.RoleUser)
	at := func(t time.Time) { e.setClock(t); a.login(); b.login(); mod.login(); admin.login() }

	check := func(c *client, period string, want map[string]string) string {
		t.Helper()
		body := c.must(c.get("/mod/stats?period="+period), 200).body
		got := facts(body)
		for k, v := range want {
			if got[k] != v {
				t.Errorf("%s, %s: %s is %q, want %q", c.name, period, k, got[k], v)
			}
		}
		return body
	}
	contains(t, check(admin, "all", map[string]string{"Posty": "0", "Anonymní posty": "0 (0 %)"}), "V tomhle období nikdo nic nenapsal")

	midnight := time.Date(2026, 6, 11, 0, 0, 0, 0, time.Local) // the first of 7 days
	at(midnight.Add(-time.Second))
	old := a.thread("b", "body", "den předtím", "as", "name", "@image", picture(20, 20)) // Wednesday 10 June, 23:59:59
	at(midnight)
	first := b.thread("hry", "subject", "Přesně o půlnoci", "body", "x", "as", "anon", "@image", animation(8)) // Thursday 0:00
	b.reply(first, "body", "1", "as", "anon")
	a.reply(first, "body", "2", "as", "anon")
	at(noon)
	a.reply(first, "body", "3", "as", "name")
	gone := b.reply(first, "body", "smazaný", "as", "name", "@image", picture(20, 20))
	b.must(b.post("/p/"+gone+"/react", "add", "2"), 303)
	empty := b.thread("b", "body", "vyprázdněný", "as", "name", "@image", picture(20, 20))
	a.reply(empty, "body", "zůstane", "as", "anon")
	for _, c := range []*client{a, b} {
		c.must(c.post("/p/"+first+"/react", "add", "1"), 303)
	}
	a.must(a.post("/p/"+gone+"/report", "reason", "x"), 303)
	a.must(a.post("/p/"+old+"/report", "reason", "x"), 303)
	b.must(b.post("/p/"+gone+"/delete"), 303)
	b.must(b.post("/p/"+empty+"/delete"), 303)

	// Left in 7 days: the anonymous thread, 3 replies to it and the one in the
	// emptied thread. The emptied thread still is a thread.
	week := map[string]string{"Posty": "5", "Thready": "2", "Lidé, kteří psali pod jménem": "1", "Obrázky v postech": "0", "Animace GIF v postech": "1",
		"Videa v postech": "0", "Otevřená nahlášení, teď": "1", "Vyřízená nahlášení v období": "1"}
	body := check(mod, "7", week)
	check(admin, "7", week)
	check(admin, "7", map[string]string{"Lidé, kteří psali, i anonymně": "2", "Anonymní posty": "4 (80 %)"})
	all := map[string]string{"Posty": "6", "Thready": "3", "Obrázky v postech": "1"}
	for _, p := range []string{"30", "365", "all", "", "nesmysl"} {
		check(mod, p, all)
	}
	contains(t, mod.get("/mod/stats").body, `href="/mod/stats?period=30" aria-current="true"`)

	days := table(t, body, "Posty a thready v čase")
	if len(days) != 7 || days["11. 6."] != "3 1" || days["17. 6."] != "2 1" || days["12. 6."] != "0 0" || days["10. 6."] != "" {
		t.Errorf("days: %v", days)
	}
	if d := table(t, mod.get("/mod/stats?period=30").body, "Posty a thready v čase"); len(d) != 30 || d["10. 6."] != "1 1" || d["19. 5."] != "0 0" {
		t.Errorf("30 days: %v", d)
	}
	if d := table(t, mod.get("/mod/stats?period=365").body, "Posty a thready v čase"); len(d) != 13 || d["6/2026"] != "6 3" || d["6/2025"] != "0 0" {
		t.Errorf("a year: %v", d)
	}
	if d := table(t, body, "Podle dnů v týdnu"); len(d) != 7 || d["čtvrtek"] != "3" || d["středa"] != "2" {
		t.Errorf("weekdays: %v", d)
	}
	if d := table(t, mod.get("/mod/stats?period=30").body, "Podle hodin"); len(d) != 24 || d["0:00"] != "3" || d["12:00"] != "2" || d["23:00"] != "1" {
		t.Errorf("hours: %v", d)
	}
	if d := table(t, body, "Podle boardů"); d["/hry/ Hry"] != "4 1" || d["/b/ Board b"] != "1 1" {
		t.Errorf("boards: %v", d)
	}
	if d := table(t, body, "Nejživější thready"); d["Přesně o půlnoci /hry/"] != "4" || len(d) != 2 {
		t.Errorf("threads: %v", d)
	}
	if d := table(t, body, "Nejpoužívanější reakce na posty z období"); d[":kachna:"]+d["kachna"] != "2" || len(d) != 1 {
		t.Errorf("reactions: %v", d)
	}

	// The overview says the same.
	page := check(mod, "all", nil)
	over := facts(mod.get("/mod").body)
	if s := facts(page); over["Posty"] != s["Posty"] || over["Thready"] != s["Thready"] || over["Otevřená nahlášení"] != s["Otevřená nahlášení, teď"] {
		t.Errorf("overview %v, statistics %v", over, s)
	}
	contains(t, mod.get("/mod").body, `href="/mod/stats"`)

	// What is connected with people is only for the admin.
	full := check(admin, "7", nil)
	if d := table(t, full, "Nejaktivnější lidé"); d["pepa"] != "3 2" || d["jana"] != "2 2" {
		t.Errorf("people: %v", d)
	}
	if d := table(t, full, "Přírůstek souborů"); len(d) != 7 || d["11. 6."] != "1 kB" || d["17. 6."] != "0" {
		t.Errorf("files: %v", d)
	}
	_, main, _ := strings.Cut(body, "<main")
	main, _, _ = strings.Cut(main, "</main>")
	lacks(t, main, "pepa", "jana", "nonymní posty", "i anonymně", "Nejaktivnější", "Přírůstek")
	a.must(a.get("/mod/stats"), 403)
}

func TestTimelineFollowsTheClocks(t *testing.T) {
	t.Parallel()
	prague, err := time.LoadLocation("Europe/Prague")
	if err != nil {
		t.Skip(err)
	}
	// Summer time began on 29 March 2026; that day has 23 hours.
	now := time.Date(2026, 3, 30, 9, 0, 0, 0, prague)
	from := since("7", now)
	if want := time.Date(2026, 3, 24, 0, 0, 0, 0, prague); !from.Equal(want) {
		t.Fatal(from)
	}
	posts := []time.Time{time.Date(2026, 3, 28, 23, 45, 0, 0, prague), time.Date(2026, 3, 29, 0, 0, 0, 0, prague),
		time.Date(2026, 3, 29, 23, 45, 0, 0, prague), time.Date(2026, 3, 30, 0, 0, 0, 0, prague)}
	rows := newTimeline("cs", "7", from, now).rows(now, len(posts), func(i int) time.Time { return posts[i] }, func(r *statRow, _ int) { r.Posts++ })
	got := ""
	for _, r := range rows {
		got += fmt.Sprintf("%s=%d ", r.Label, r.Posts)
	}
	if got != "24. 3.=0 25. 3.=0 26. 3.=0 27. 3.=0 28. 3.=1 29. 3.=2 30. 3.=1 " {
		t.Error(got)
	}
	if r := newTimeline("cs", "all", now.AddDate(-5, 0, 0), now).rows(now, 0, nil, nil); len(r) != 6 || r[0].Label != "2021" {
		t.Error(r)
	}
}

// With STATS_POSTS=100000 the test measures a large instance.
func TestStatisticsAreQuick(t *testing.T) {
	n := 3000
	fmt.Sscan(os.Getenv("STATS_POSTS"), &n)
	e := newEnv(t)
	admin := e.setup()
	admin.board("b", "50")
	db, err := sql.Open("sqlite", filepath.Join(e.dir, store.DatabaseName))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	now := e.clock.Unix()
	for _, q := range []string{
		`WITH RECURSIVE i(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM i WHERE n < ?1) INSERT INTO users (id, name, name_key, created_at) SELECT 100 + n, 'u' || n, 'u' || n, 1 FROM i WHERE n <= 200`,
		`WITH RECURSIVE i(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM i WHERE n < ?1) INSERT INTO files (id, key, mime, thumb_mime, size, width, height) SELECT 1000 + n, 'k' || n, 'image/jpeg', '', 1000, 1, 1 FROM i WHERE n % 4 = 0`,
		`WITH RECURSIVE i(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM i WHERE n < ?1) INSERT INTO posts (id, thread_id, user_id, anon_number, body, file_id, created_at)
			SELECT n, n - n % 50 + 1, 101 + n * 7 % 200, CASE WHEN n % 3 = 0 THEN 1 END, 'text ' || n, CASE WHEN n % 4 = 0 THEN 1000 + n END, ?2 - (?1 - n) * 600 FROM i WHERE n % 50 > 0`,
		`INSERT INTO threads (id, board_id, created_at, bumped_at) SELECT id, 1, created_at, created_at FROM posts WHERE id = thread_id AND ?1 + ?2 > 0`,
		`INSERT INTO post_reactions SELECT id, user_id, 1 + id % 8 FROM posts WHERE id % 2 = 0 AND ?1 + ?2 > 0`,
	} {
		args := []any{n, now}
		if !strings.Contains(q, "?2") {
			args = args[:1]
		}
		if _, err := tx.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"7", "30", "365", "all"} {
		start := time.Now()
		r := admin.must(admin.get("/mod/stats?period="+p), 200)
		took := time.Since(start)
		t.Logf("%s: %s posts in %v", p, facts(r.body)["Posty"], took.Round(time.Millisecond))
		if took > 10*time.Second { // generous, tests run side by side
			t.Errorf("%s took %v", p, took)
		}
	}
	if _, err := e.st.Totals(context.Background()); err != nil {
		t.Error(err)
	}
}
