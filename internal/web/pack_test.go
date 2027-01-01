package web

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/eingorz/kachana/internal/store"
)

func zipOf(t *testing.T, kv ...string) string {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for i := 0; i < len(kv); i += 2 {
		w, err := z.Create(kv[i])
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(w, kv[i+1])
	}
	z.Close()
	return b.String()
}

func emoteList(items string) string {
	return `{"format": "kachana-emotes", "version": 1, "emotes": [` + items + `]}`
}

// emotes describes all reactions of an instance with their images.
func (e *env) emotes() (out []string) {
	e.t.Helper()
	list, err := e.st.Reactions(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	for _, r := range list {
		f, mime, err := e.st.OpenFile(context.Background(), r.Key, false)
		if err != nil {
			e.t.Fatal(r.Name, err)
		}
		b, _ := io.ReadAll(f)
		f.Close()
		out = append(out, fmt.Sprintf("%s %d %v %s %x", r.Name, r.Position, r.Retired, mime, b))
	}
	return out
}

func (e *env) uploads() int {
	m, _ := filepath.Glob(filepath.Join(e.dir, "uploads", "*", "*"))
	return len(m)
}

func TestEmotesMoveBetweenInstances(t *testing.T) {
	t.Parallel()
	from, to := newEnv(t), newEnv(t)
	a, b := from.setup(), to.setup()
	webp, err := os.ReadFile("../media/testdata/animated.webp")
	if err != nil {
		t.Fatal(err)
	}
	a.must(a.post("/admin/reactions", "name", "siroky", "position", "20", "@image", picture(200, 50)), 303)
	a.must(a.post("/admin/reactions", "name", "tanec", "position", "9", "@image", animation(24)), 303)
	a.must(a.post("/admin/reactions", "name", "webp", "position", "10", "@image", string(webp)), 303)
	a.must(a.post("/admin/reactions", "id", "9", "name", "siroky", "position", "20", "retired", "1"), 303)

	r := a.must(a.get("/admin/reactions/export"), 200)
	contains(t, r.header.Get("Content-Disposition"), "attachment", "emotes.zip")
	z, err := zip.NewReader(strings.NewReader(r.body), int64(len(r.body)))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range z.File {
		if f.Name == "emotes.json" {
			in, _ := f.Open()
			b, _ := io.ReadAll(in)
			contains(t, string(b), `"format": "kachana-emotes"`, `"file": "images/tanec.gif"`, `"retired": true`)
			lacks(t, string(b), `"id"`, "sef", "count")
		}
	}

	load := func(c *client, data string) response { return c.post("/admin/reactions/import", "@pack", data) }
	page := b.must(load(b, r.body), 303).location
	contains(t, b.must(b.get(page), 200).body, "Nové: 3, stejné: 8, kolize: 0, chybné: 0", ">přidá se<")
	if img := b.must(b.get(page+"/8"), 200); img.header.Get("Content-Type") != "image/gif" {
		t.Error(img.header)
	}
	if n := len(to.emotes()); n != 8 {
		t.Errorf("%d reactions before the import was confirmed", n)
	}
	b.must(b.post(page), 303)
	if x, y := strings.Join(from.emotes(), "\n"), strings.Join(to.emotes(), "\n"); x != y {
		t.Error("the instances differ")
	}
	contains(t, b.get("/admin/log").body, "Import reakcí", "nové: 3, nahrazené: 0")
	b.must(b.post(page), 404) // it is gone

	// Once more: nothing is doubled.
	files := to.uploads()
	page = b.must(load(b, r.body), 303).location
	contains(t, b.get(page).body, "Nové: 0, stejné: 11, kolize: 0")
	b.must(b.post(page), 303)
	if x, y := strings.Join(from.emotes(), "\n"), strings.Join(to.emotes(), "\n"); x != y || to.uploads() != files {
		t.Error("the second import changed something")
	}
}

func TestEmoteClashes(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.board("b", "10")
	op := admin.thread("b", "body", "x", "@image", picture(20, 20))
	admin.must(admin.post("/p/"+op+"/react", "add", "1"), 303)
	admin.must(admin.post("/p/"+op+"/react", "add", "2"), 303)
	before := e.emotes()
	data := zipOf(t, "slozka/emotes.json", emoteList(`{"name": "kachna", "file": "images/a.png", "position": 5}, {"name": "smich", "file": "images/a.png"},
		{"name": "smutek", "file": "images/b.png", "position": 30, "retired": true}`),
		"slozka/images/a.png", picture(30, 30), "slozka/images/b.png", picture(40, 20))
	start := func() (string, string) {
		p := admin.must(admin.post("/admin/reactions/import", "@pack", data), 303).location
		return p, admin.must(admin.get(p), 200).body
	}
	page, body := start()
	contains(t, body, "kolize: 3", `name="choice0" value="keep" checked`, `value="kachna_2"`)
	admin.must(admin.post(page), 303) // by default everything stays
	if fmt.Sprint(e.emotes()) != fmt.Sprint(before) {
		t.Fatal("the default changed something")
	}

	page, _ = start()
	// A name that is taken or wrong stops all of it.
	for _, bad := range []string{"srdce", "Ž", "smich"} {
		admin.must(admin.post(page, "choice0", "replace", "choice1", "rename", "name1", bad), 422)
	}
	admin.must(admin.post(page, "choice0", "rename", "name0", "stejny", "choice1", "rename", "name1", "stejny"), 422)
	admin.must(admin.post(page, "choice0", "nesmysl"), 400)
	files := e.uploads()
	if fmt.Sprint(e.emotes()) != fmt.Sprint(before) {
		t.Fatal("a refused import left something behind")
	}
	admin.must(admin.post(page, "choice0", "replace", "choice1", "rename", "name1", "smich_jiny", "choice2", "keep"), 303)
	list, _ := e.st.Reactions(context.Background())
	names := map[string]store.Reaction{}
	for _, r := range list {
		names[r.Name] = r
	}
	if len(list) != 9 || names["kachna"].ID != 1 || names["kachna"].Position != 5 || names["smich_jiny"].ID == 0 || names["smutek"].Retired {
		t.Errorf("%+v", names)
	}
	if n := e.uploads(); n != files+2 { // one new emote with its preview, the replaced one went away
		t.Errorf("%d files, before %d", n, files)
	}
	// What was used stays with the post, now with the new image.
	got, err := e.st.PostReactions(context.Background(), 1, []int64{atoi(t, op)})
	if err != nil || len(got[atoi(t, op)]) != 2 {
		t.Fatal(got, err)
	}
	contains(t, admin.get("/t/"+op).body, names["kachna"].Key, `title=":smich:"`)
}

func TestBadPackagesChangeNothing(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	mod, user := admin.member("moda", store.RoleMod), admin.member("pepa", store.RoleUser)
	before, files := fmt.Sprint(e.emotes()), e.uploads()
	ok := `{"name": "novy", "file": "images/a.png"}`
	for want, data := range map[string]string{
		"není zip":              "nesmysl",
		"kolem řádku 1":         zipOf(t, "emotes.json", "{"),
		"nepovolenou cestu":     zipOf(t, "emotes.json", emoteList(ok), "images/a.png", picture(9, 9), "../ven.png", "x"),
		"Balíček je moc velký":  zipOf(t, "emotes.json", emoteList(ok), "images/a.png", strings.Repeat("\x00", 3<<20)),
		"právě jeden soubor em": zipOf(t, "images/a.png", picture(9, 9)),
	} {
		contains(t, admin.must(admin.post("/admin/reactions/import", "@pack", data), 422).body, want)
	}
	admin.must(admin.post("/admin/reactions/import"), 422)

	// A single wrong emote blocks the good ones too.
	data := zipOf(t, "emotes.json", emoteList(ok+`, {"name": "chybi", "file": "images/neni.png"}, {"name": "svg", "file": "images/b.svg"}`),
		"images/a.png", picture(9, 9), "images/b.svg", "<svg xmlns='http://www.w3.org/2000/svg'><script>alert(1)</script></svg>")
	page := admin.must(admin.post("/admin/reactions/import", "@pack", data), 303).location
	body := admin.get(page).body
	contains(t, body, "chybné: 2", "Obrázek images/neni.png v balíčku není", "Vyber obrázek PNG, WebP nebo GIF", "neuloží nic")
	if regexp.MustCompile(`<button class="primary">Importovat`).MatchString(body) {
		t.Error("the import is offered")
	}
	admin.must(admin.post(page), 422)
	admin.must(admin.get(page+"/2"), 404)
	admin.must(admin.get(page+"/99"), 404)

	good := zipOf(t, "emotes.json", emoteList(ok), "images/a.png", picture(9, 9))
	page = admin.must(admin.post("/admin/reactions/import", "@pack", good), 303).location
	for _, c := range []*client{mod, user} {
		c.must(c.get("/admin/reactions/export"), 403)
		c.must(c.post("/admin/reactions/import", "@pack", good), 403)
		c.must(c.get(page), 403)
		c.must(c.get(page+"/0"), 403)
		c.must(c.post(page), 403)
	}
	// Another admin does not get to it either.
	other := admin.member("druhy", store.RoleAdmin)
	other.must(other.get(page), 404)
	other.must(other.post(page), 404)
	if fmt.Sprint(e.emotes()) != before || e.uploads() != files {
		t.Error("something was written")
	}
	if m, _ := filepath.Glob(filepath.Join(e.dir, ".kachana-tmp*")); len(m) != 0 {
		t.Error("temporary files stayed")
	}
}
