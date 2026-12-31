package web

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/eingorz/kachana/internal/store"
)

func animation(side int) string {
	pal := color.Palette{color.Transparent, color.Black}
	g := &gif.GIF{}
	for i := range 3 {
		f := image.NewPaletted(image.Rect(0, 0, side, side), pal)
		f.SetColorIndex(i, i, 1)
		g.Image, g.Delay = append(g.Image, f), append(g.Delay, 10)
	}
	var b bytes.Buffer
	gif.EncodeAll(&b, g)
	return b.String()
}

func TestReactions(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.board("b", "10")
	mod, a, b := admin.member("moda", store.RoleMod), admin.member("alice", store.RoleUser), admin.member("bob", store.RoleUser)
	op := a.thread("b", "body", "hodnoť :kachna: :neni:")
	button := func(c *client, post string) []string {
		t.Helper()
		m := regexp.MustCompile(`reaction" name="(\w+)" value="(\d+)" aria-pressed="(\w+)" title=":(\w+):"( disabled)?[^\n]*<span>(\d+)</span>`).
			FindStringSubmatch(article(t, c.get("/t/"+op).body, post))
		if m == nil {
			return nil
		}
		return m[1:]
	}
	expect := func(c *client, want string) {
		t.Helper()
		if got := strings.Join(button(c, op), " "); got != want {
			t.Errorf("%s sees %q, want %q", c.name, got, want)
		}
	}
	contains(t, article(t, b.get("/t/"+op).body, op), `<img class="emote" src="/file/`, `alt=":kachna:"`, ":neni:")

	path := "/p/" + op + "/react"
	contains(t, b.must(b.get(path), 200).body, `class="picker"`, `title=":rizek:"`)
	if l := b.must(b.post(path, "add", "1"), 303).location; l != "/t/"+op+"#p"+op {
		t.Errorf("leads to %q", l)
	}
	b.must(b.post(path, "add", "1"), 303) // twice is once
	a.must(a.post(path, "add", "1"), 303)
	expect(b, "remove 1 true kachna  2")
	expect(mod, "add 1 false kachna  2")
	for _, c := range []*client{mod, admin} {
		for _, p := range []string{"/t/" + op, path} {
			post := article(t, c.get(p).body, op)
			if _, row, _ := strings.Cut(post, `class="reactions"`); strings.Contains(row, "bob") || strings.Contains(row, "alice") {
				t.Errorf("%s sees who reacted", c.name)
			}
		}
	}

	// The script gets just the row of buttons.
	req, _ := http.NewRequest("POST", e.srv.URL+path, strings.NewReader("remove=1&csrf="+b.csrf))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Fragment", "1")
	r := b.must(b.do(req), 200)
	contains(t, r.body, `<form class="reactions"`, "<span>1</span>")
	if strings.Contains(r.body, "<html") {
		t.Error("the whole page came back")
	}
	expect(b, "add 1 false kachna  1")

	// Retired: old ones stay and can be taken back, new ones cannot be added.
	admin.must(admin.post("/admin/reactions", "id", "1", "name", "kachna", "position", "0", "retired", "1"), 303)
	expect(a, "remove 1 true kachna  1")
	expect(b, "add 1 false kachna  disabled 1")
	b.must(b.post(path, "add", "1"), 404)
	if strings.Contains(b.get(path).body[strings.Index(b.get(path).body, `class="picker"`):], ":kachna:") {
		t.Error("retired reaction is offered")
	}
	contains(t, article(t, b.get("/t/"+op).body, op), `alt=":kachna:"`)
	a.must(a.post(path, "remove", "1"), 303)
	expect(a, "")

	b.must(b.post(path, "add", "999"), 404)
	b.must(b.post(path, "add", "x"), 400)
	b.must(b.post("/p/999/react", "add", "2"), 404)
	b.must(b.get("/p/999/react"), 404)

	// An emptied first post loses its reactions.
	b.must(b.post(path, "add", "2"), 303)
	b.reply(op, "body", "x")
	a.must(a.post("/p/"+op+"/delete"), 303)
	b.must(b.post(path, "add", "2"), 404)
	if n, err := e.st.PostReactions(context.Background(), 1, []int64{1}); err != nil || len(n) != 0 {
		t.Errorf("reactions of a deleted post: %v, %v", n, err)
	}

	for i := range reactionsPerMinute + 1 {
		if c := b.post("/p/2/react", "add", "2").code; i == reactionsPerMinute && c != 429 {
			t.Errorf("no limit: %d", c)
		}
	}
}

func TestReactionAdministration(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.board("b", "10")
	mod := admin.member("moda", store.RoleMod)
	mod.must(mod.get("/admin/reactions"), 403)
	mod.must(mod.post("/admin/reactions", "name", "x1", "position", "0"), 403)

	contains(t, admin.must(admin.get("/admin/reactions"), 200).body, `value="kachna"`, `value="rizek"`)
	add := func(code int, name, img string) response {
		t.Helper()
		return admin.must(admin.post("/admin/reactions", "name", name, "position", "0", "@image", img), code)
	}
	add(303, ":Tanec:", animation(20))
	add(303, "velka", picture(900, 300))
	add(422, "tanec", picture(5, 5))
	add(422, "12", picture(5, 5))
	add(422, "řízek", picture(5, 5))
	add(422, "obri", animation(600))
	add(422, "svg", "<svg xmlns='http://www.w3.org/2000/svg'/>")
	var jpg bytes.Buffer
	jpeg.Encode(&jpg, image.NewRGBA(image.Rect(0, 0, 5, 5)), nil)
	add(422, "fotka", jpg.String())
	admin.must(admin.post("/admin/reactions", "name", "nic", "position", "0"), 422)

	list, err := e.st.Reactions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]store.Reaction{}
	for _, r := range list {
		keys[r.Name] = r
	}
	r := mod.must(mod.get("/file/"+keys["tanec"].Key), 200)
	if g, err := gif.DecodeAll(strings.NewReader(r.body)); err != nil || len(g.Image) != 3 {
		t.Errorf("the animation is gone: %v", err)
	}
	r = mod.must(mod.get("/file/"+keys["velka"].Key), 200)
	if c, _, err := image.DecodeConfig(strings.NewReader(r.body)); err != nil || c.Width != 128 {
		t.Errorf("large image: %+v, %v", c, err)
	}
	guest := e.client()
	guest.must(guest.get("/file/"+keys["tanec"].Key), 303)

	id := fmt.Sprint(keys["tanec"].ID)
	admin.must(admin.post("/admin/reactions", "id", id, "name", "kachna", "position", "0"), 422)
	admin.must(admin.post("/admin/reactions", "id", id, "name", "polka", "position", "7"), 303)
	admin.must(admin.post("/admin/reactions", "id", "999", "name", "nikdo", "position", "7"), 404)
	op := mod.thread("b", "body", ":polka: :tanec:")
	contains(t, article(t, mod.get("/t/"+op).body, op), `alt=":polka:"`, "> :tanec:")
}

// The default set comes once; what the admin did to it stays.
func TestDefaultReactionsComeOnce(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	first, err := st.Reactions(ctx)
	if err != nil || len(first) != 8 || first[0].Name != "kachna" {
		t.Fatalf("%+v, %v", first, err)
	}
	first[0].Name = "jina"
	if err := st.SaveReaction(ctx, first[0]); err != nil {
		t.Fatal(err)
	}
	st.Close()
	if st, err = store.Open(dir); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if again, err := st.Reactions(ctx); err != nil || len(again) != 8 || again[0].Name != "jina" {
		t.Errorf("%+v, %v", again, err)
	}
}
