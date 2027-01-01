package web

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/eingorz/kachana/internal/store"
)

func (e *env) order() string {
	e.t.Helper()
	cats, err := e.st.Categories(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	return strings.Join(store.BoardOrder(cats), " ")
}

func TestBoardOrder(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.board("b", "10")
	for _, name := range []string{"Druhá", "Prázdná"} {
		admin.must(admin.post("/admin/categories", "name", name), 303)
	}
	admin.must(admin.post("/admin/boards", "category", "1", "name", "Fotky"), 303)
	admin.must(admin.post("/admin/boards", "category", "2", "name", "Hry"), 303)
	const old = "c1 b1 b2 c2 b3 c3"
	if got := e.order(); got != old {
		t.Fatal(got)
	}
	send := func(code int, was, order, moved string) response {
		t.Helper()
		return admin.must(admin.post("/admin/boards/order", "was", was, "order", order, "moved", moved), code)
	}

	// Nobody else may do it, and nothing wrong changes anything.
	mod, user := admin.member("moda", store.RoleMod), admin.member("pepa", store.RoleUser)
	for _, c := range []*client{mod, user} {
		for path, kv := range map[string][]string{
			"/admin/boards/order":        {"was", old, "order", "c1 b2 b1 c2 b3 c3"},
			"/admin/boards/move":         {"down", "b1"},
			"/admin/boards":              {"category", "1", "name", "Cizí"},
			"/admin/categories":          {"name", "Cizí"},
			"/admin/boards/3/delete":     nil,
			"/admin/categories/3/delete": nil,
			"/admin/reactions/order":     {"was", "r1", "order", "r1"},
			"/admin/reactions/move":      {"down", "r1"},
		} {
			c.must(c.post(path, kv...), 403)
		}
		c.must(c.get("/admin/boards"), 403)
	}
	good := admin.csrf
	admin.csrf = "x"
	admin.must(admin.post("/admin/boards/order", "was", old, "order", "c1 b2 b1 c2 b3 c3"), 403)
	admin.csrf = good
	contains(t, send(409, "c1 b2 b1 c2 b3 c3", old, "b1").body, "změnil někdo jiný", `data-order="`+old+`"`)
	for _, bad := range []string{"", "c1 b1 b2 c2 c3", old + " b3", old + " b9", "b1 c1 b2 c2 b3 c3", "c1 b1 b2 b3 c3"} {
		contains(t, send(422, old, bad, "b1").body, "Pořadí nesedí", `data-order="`+old+`"`)
	}
	if got := e.order(); got != old {
		t.Fatalf("refused, but the order is %s", got)
	}

	for _, step := range []struct{ order, moved string }{
		{"c1 b2 b1 c2 b3 c3", "b1"}, // in the category
		{"c1 b2 c2 b1 b3 c3", "b1"}, // to another one
		{"c1 b2 c2 b3 c3 b1", "b1"}, // to an empty one
		{"c3 b1 c1 b2 c2 b3", "c3"}, // a category with its board
		{"c1 b2 c2 b3 c3 b1", "c3"}, // and back
	} {
		send(303, e.order(), step.order, step.moved)
		if got := e.order(); got != step.order {
			t.Fatalf("%s instead of %s", got, step.order)
		}
	}
	// The top bar and the main page have the same order.
	page := admin.must(admin.get("/"), 200).body
	for _, r := range []string{`(?s)<nav class="quick".*?/b/fotky/.*?/b/hry/.*?/b/b/.*?</nav>`, `(?s)col-boards.*?/fotky/.*?/hry/.*?/b/.*?</section>`} {
		if !regexp.MustCompile(r).MatchString(page) {
			t.Errorf("the page does not match %s", r)
		}
	}
	log := admin.must(admin.get("/admin/log"), 200).body
	contains(t, log, "Kategorie: 1. → 2.", "Kategorie → Druhá", "Druhá → Prázdná", "Přesun kategorie Prázdná", "3. → 1.", "1. → 3.")
	if n := strings.Count(log, "<b>Přesun"); n != 5 {
		t.Errorf("%d entries about 5 moves", n)
	}

	// The buttons for when there are no scripts.
	for _, step := range [][3]string{
		{"up", "b1", "c1 b2 c2 b3 b1 c3"}, {"up", "b1", "c1 b2 c2 b1 b3 c3"}, {"down", "c1", "c2 b1 b3 c1 b2 c3"},
		{"up", "b1", "c2 b1 b3 c1 b2 c3"}, {"down", "b2", "c2 b1 b3 c1 c3 b2"}, {"down", "x", "c2 b1 b3 c1 c3 b2"},
	} {
		admin.must(admin.post("/admin/boards/move", step[0], step[1]), 303)
		if got := e.order(); got != step[2] {
			t.Errorf("%s %s: %s", step[0], step[1], got)
		}
	}
}

func TestNewBoardFromName(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.board("b", "10")
	r := admin.must(admin.post("/admin/boards", "category", "1", "name", "Žluťoučký kůň"), 303)
	if r.location != "/admin/boards?ok=saved#b2" {
		t.Error(r.location)
	}
	b, err := e.st.Board(context.Background(), "zlutouckykun")
	if err != nil || b.Name != "Žluťoučký kůň" || b.ThreadLimit != 100 {
		t.Errorf("%+v, %v", b, err)
	}
	for in, want := range map[string]string{"Łódź & Ørsted ß 2": "lodzorsteds2", "鴨": "", "Nejneobhospodařovávatelnější": "nejneobhospo"} {
		if got := slugFrom(in); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}

	// A wrong form comes back as it was written, with the error at the field.
	was := e.order()
	form := func(code int, want string, kv ...string) {
		t.Helper()
		body := admin.must(admin.post("/admin/boards", append(kv, "description", "Popisek", "thread_limit", "77")...), code).body
		_, body, _ = strings.Cut(body, `name="board" open`)
		contains(t, strings.SplitN(body, "</form>", 2)[0], want, `value="Popisek"`, `value="77"`)
	}
	form(422, `<span class="error" role="alert" id="wrong">Adresu /b/ už má jiný board.`, "category", "1", "name", "B")
	form(422, "Adresu /b/ už má", "category", "1", "name", "Jiný", "slug", "B")
	form(422, "Adresa může mít", "category", "1", "name", "Jiný", "slug", "řízek")
	form(422, "aspoň jedno písmeno", "category", "1", "name", "鴨")
	form(422, "Vyplň", "category", "1", "name", " ", "slug", "x")
	form(422, "Adresu /b/ už má", "id", "2", "category", "1", "category_was", "1", "name", "Kůň", "slug", "b")
	form(422, "Adresa může mít", "id", "2", "category", "1", "name", "Kůň", "slug", "")
	admin.must(admin.post("/admin/boards", "category", "1", "name", "X", "thread_limit", "0"), 422)
	admin.must(admin.post("/admin/boards", "category", "99", "name", "X"), 409)
	admin.must(admin.post("/admin/boards", "id", "99", "name", "X", "slug", "x", "thread_limit", "5"), 409)
	if got := e.order(); got != was {
		t.Errorf("a refused form changed the boards: %s", got)
	}

	// An old form does not take back a move somebody made meanwhile.
	admin.must(admin.post("/admin/categories", "name", "Druhá"), 303)
	admin.must(admin.post("/admin/boards/order", "was", "c1 b1 b2 c2", "order", "c1 b1 c2 b2"), 303)
	edit := []string{"id", "2", "name", "Kůň", "slug", "kun", "thread_limit", "5", "category", "1"}
	admin.must(admin.post("/admin/boards", append(edit, "category_was", "1")...), 303)
	if got := e.order(); got != "c1 b1 c2 b2" {
		t.Error(got)
	}
	admin.must(admin.post("/admin/boards", append(edit, "category_was", "2")...), 303)
	if got := e.order(); got != "c1 b1 b2 c2" {
		t.Error(got)
	}

	// Only empty ones can be deleted, and the page says so.
	admin.thread("b", "body", "x")
	page := admin.must(admin.get("/admin/boards"), 200).body
	contains(t, page, "Smazat jde jen prázdný board", `action="/admin/boards/2/delete" data-confirm="Opravdu smazat tenhle board? /kun/"`)
	lacks(t, page, `action="/admin/boards/1/delete"`, "Pořadí<")
	admin.must(admin.post("/admin/boards/1/delete"), 422)
	admin.must(admin.post("/admin/categories/1/delete"), 422)
	admin.must(admin.post("/admin/boards/2/delete"), 303)
	admin.must(admin.post("/admin/categories/2/delete"), 303)
	if got := e.order(); got != "c1 b1" {
		t.Error(got)
	}
}

func TestReactionOrder(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	names := func() (out string) {
		for _, m := range regexp.MustCompile(`name="name" value="(\w+)"`).FindAllStringSubmatch(admin.must(admin.get("/admin/reactions"), 200).body, -1) {
			out += m[1] + " "
		}
		return out
	}
	first := names()
	list, err := e.st.Reactions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	was := store.ReactionOrder(list)
	order := strings.Join(append(append([]string{}, was[1:]...), was[0]), " ")
	admin.must(admin.post("/admin/reactions/order", "was", order, "order", order), 409)
	admin.must(admin.post("/admin/reactions/order", "was", strings.Join(was, " "), "order", order[:5]), 422)
	if names() != first {
		t.Error("a refused order changed something")
	}
	admin.must(admin.post("/admin/reactions/order", "was", strings.Join(was, " "), "order", order, "moved", was[0]), 303)
	head, rest, _ := strings.Cut(first, " ")
	if got := names(); got != rest+head+" " {
		t.Errorf("%q", got)
	}
	// Saving the name keeps the place, a new one is the last.
	admin.must(admin.post("/admin/reactions", "id", was[0][1:], "name", "kvak"), 303)
	admin.must(admin.post("/admin/reactions", "name", "nova", "@image", picture(5, 5)), 303)
	if got := names(); got != rest+"kvak nova " {
		t.Errorf("%q", got)
	}
	admin.must(admin.post("/admin/reactions/move", "up", "r9"), 303)
	if got := names(); got != rest+"nova kvak " {
		t.Errorf("%q", got)
	}
	contains(t, admin.get("/admin/log").body, "Přesun reakce :kachna:", fmt.Sprintf("1. → %d.", len(was)))
}

// The first boards are arranged before they exist.
func TestSetupBoardsWithoutScripts(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	u, _ := url.Parse(e.app.SetupURL())
	admin := e.client()
	admin.must(admin.post(u.RequestURI(), "name", "admin", "password", pw, "password2", pw), 303)
	look := []string{"name", "K", "anon_name", "A", "accent", "#7aa2f7", "theme", "dark", "lang", "cs"}
	admin.get("/setup/look")
	admin.must(admin.post("/setup/look", look...), 303)
	admin.must(admin.post("/setup/mascot", "use", "default"), 303)

	fields := regexp.MustCompile(`<input[^>]*? name="((?:item|category|on|name|slug)\d*)"[^>]*? value="([^"]*)"([^>]*)>|<input type="hidden" name="(item)" value="([^"]*)">`)
	read := func(body string) (kv []string) {
		for _, m := range fields.FindAllStringSubmatch(body, -1) {
			if m[4] != "" {
				kv = append(kv, m[4], m[5])
			} else if !strings.HasPrefix(m[1], "on") || strings.Contains(m[3], "checked") {
				kv = append(kv, m[1], m[2])
			}
		}
		return kv
	}
	form := read(admin.must(admin.get("/setup/boards"), 200).body)
	press := func(name, value string) {
		t.Helper()
		form = read(admin.must(admin.post("/setup/boards", append(form, name, value)...), 200).body)
	}
	press("down", "b0")      // b goes behind foto
	press("up", "c1")        // the second category first
	press("add", "category") // with an empty row
	set := func(name, value string) {
		for i := 0; i < len(form); i += 2 {
			if form[i] == name {
				form[i+1] = value
				return
			}
		}
		t.Fatalf("no field %s", name)
	}
	set("category9", "Zvířata")
	set("name9", "Žluťoučký kůň")
	if e.order() != "" {
		t.Error("something exists already")
	}
	admin.must(admin.post("/setup/boards", form...), 303)
	cats, err := e.st.Categories(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var got string
	for _, c := range cats {
		got += c.Name + ":"
		for _, b := range c.Boards {
			got += " " + b.Slug
		}
		got += "; "
	}
	if got != "Zájmy: hry hudba film jidlo; Obecné: foto b meme; Zvířata: zlutouckykun; " {
		t.Error(got)
	}
}
