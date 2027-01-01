package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/eingorz/kachana/internal/store"
)

// outline is a drawing with a transparent background.
func outline() string {
	img := image.NewNRGBA(image.Rect(0, 0, 90, 60))
	for i := range 40 {
		img.Set(20+i, 10+i, color.Black)
		img.Set(20, 10+i, color.Black)
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.String()
}

func lacks(t *testing.T, body string, words ...string) {
	t.Helper()
	for _, w := range words {
		if strings.Contains(body, w) {
			t.Errorf("unexpected %q", w)
		}
	}
}

func TestSetupSteps(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.app.ImportCommand = "kachana import 'moje data'"
	guest, admin := e.client(), e.client()
	for _, step := range []string{"look", "boards", "invite"} {
		if l := guest.must(guest.get("/setup/"+step), 303).location; l != "/setup" {
			t.Errorf("%s before the account: %q", step, l)
		}
	}
	u, _ := url.Parse(e.app.SetupURL())
	r := admin.must(admin.post(u.RequestURI(), "name", "sef", "password", pw, "password2", pw), 303)
	if r.location != "/setup/look" {
		t.Fatal(r.location)
	}
	// The code is used up although the rest is not done yet.
	if l := guest.must(guest.get(u.RequestURI()), 303).location; l != "/setup/look" {
		t.Error(l)
	}
	guest.must(guest.post(u.RequestURI(), "name", "zlodej", "password", pw, "password2", pw), 303)
	if _, err := e.st.UserByName(context.Background(), "zlodej"); err == nil {
		t.Fatal("the code worked twice")
	}
	if l := guest.must(guest.get("/setup/look"), 303).location; !strings.HasPrefix(l, "/login") {
		t.Error(l)
	}
	guest.must(guest.post("/setup/look", "name", "Cizí"), 303)

	contains(t, admin.must(admin.get("/"), 200).body, "/setup/look")
	// No skipping ahead.
	if l := admin.must(admin.get("/setup/invite"), 303).location; l != "/setup/look" {
		t.Error(l)
	}
	admin.get("/setup/look")
	look := []string{"name", "Rybník", "anon_name", "Kapr", "accent", "#7aa2f7", "theme", "light", "lang", "cs"}
	contains(t, admin.must(admin.post("/setup/look", append([]string{"name", " "}, look[2:]...)...), 422).body, "Vyplň název", "Kapr")
	admin.must(admin.post("/setup/look", "name", "x", "anon_name", "y", "accent", "#7aa2f7", "theme", "zlý", "lang", "cs"), 400)
	admin.must(admin.post("/setup/look", look...), 303)

	// Interrupted here; a new login continues with the same step.
	admin = e.client()
	admin.name = "sef"
	admin.login()
	if l := admin.must(admin.get("/setup"), 303).location; l != "/setup/mascot" {
		t.Error(l)
	}
	admin.get("/setup/mascot")
	contains(t, admin.must(admin.post("/setup/mascot", "use", "outline"), 422).body, "Vyber obrázek")
	admin.must(admin.post("/setup/mascot", "use", "outline", "@image", outline()), 303)

	page := admin.must(admin.get("/setup/boards"), 200).body
	contains(t, page, "kachana import &#39;moje data&#39;", `value="foto"`)
	bad := admin.must(admin.post("/setup/boards", "item", "c0", "category0", "Obecné", "item", "b0", "on0", "1", "slug0", "Á", "name0", "Áčko"), 422).body
	contains(t, bad, "Adresa může mít", "Áčko")
	admin.must(admin.post("/setup/boards", "item", "c0", "category0", "O", "item", "b0", "on0", "1", "slug0", "b", "name0", "B", "item", "b1", "on1", "1", "slug1", "b", "name1", "C"), 422)
	admin.must(admin.post("/setup/boards", "item", "c0", "category0", "Obecné", "item", "b0", "on0", "1", "slug0", "/B/", "name0", "Cokoliv",
		"item", "b1", "slug1", "hry", "name1", "Hry", "item", "c2", "category2", "", "item", "b2", "on2", "1", "slug2", "", "name2", ""), 303)
	cats, err := e.st.Categories(context.Background())
	if err != nil || len(cats) != 1 || len(cats[0].Boards) != 1 || cats[0].Boards[0].Slug != "b" {
		t.Fatalf("%+v %v", cats, err)
	}
	// Going back keeps the progress and creates nothing twice.
	contains(t, admin.must(admin.get("/setup/boards"), 200).body, "už existují")
	admin.must(admin.post("/setup/boards"), 303)
	admin.must(admin.post("/setup/look", look...), 303)
	if l := admin.get("/setup").location; l != "/setup/invite" {
		t.Error(l)
	}
	page = admin.must(admin.get("/setup/invite"), 200).body
	invites, _ := e.st.Invites(context.Background())
	if len(invites) != 1 {
		t.Fatalf("%d invites", len(invites))
	}
	contains(t, page, "http://kachna.test:9000/invite/"+invites[0].Token)
	friend := e.client()
	contains(t, friend.must(friend.get("/invite/"+invites[0].Token), 200).body, "Rybník")
	friend.must(friend.post("/invite/"+invites[0].Token, "name", "kamos", "password", pw, "password2", pw), 303)
	lacks(t, friend.must(friend.get("/"), 200).body, "/setup")
	friend.must(friend.get("/setup/look"), 403)
	friend.must(friend.post("/setup/look", look...), 403)

	admin.must(admin.post("/setup/invite"), 303)
	lacks(t, admin.get("/").body, "/setup")
	for _, p := range []string{"/setup", "/setup/look", u.RequestURI()} {
		if l := admin.must(admin.get(p), 303).location; l != "/" {
			t.Errorf("%s after the setup: %q", p, l)
		}
	}
	look[1] = "Jinak"
	admin.must(admin.post("/setup/look", look...), 303)
	if st, _ := e.st.Settings(context.Background()); st.Name != "Rybník" || st.Theme != "light" || st.Setup != "" {
		t.Errorf("%+v", st)
	}
}

func TestBrandUploads(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	member, mod := admin.member("pepa", store.RoleUser), admin.member("moda", store.RoleMod)
	guest := e.client()
	admin.get("/admin/instance")

	type icons struct {
		Icons []struct{ Src, Sizes, Purpose string }
	}
	manifest := func() (m icons) {
		if err := json.Unmarshal([]byte(guest.must(guest.get("/manifest.webmanifest"), 200).body), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	before := manifest()
	for _, c := range []*client{member, mod} {
		for _, kind := range []string{"logo", "mascot", "icon", "css"} {
			c.must(c.post("/admin/instance/"+kind, "use", "colour", "css", "a{}", "@image", outline()), 403)
		}
	}
	var huge bytes.Buffer
	png.Encode(&huge, image.NewGray(image.Rect(0, 0, 9000, 6000)))
	svg := `<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`
	for _, kind := range []string{"logo", "mascot", "icon"} {
		p := "/admin/instance/" + kind
		contains(t, admin.must(admin.post(p, "use", "colour", "@image", svg), 422).body, "SVG ne")
		contains(t, admin.must(admin.post(p, "use", "colour", "@image", "\x89PNG\r\n\x1a\n<script>"), 422).body, "poškozený")
		contains(t, admin.must(admin.post(p, "use", "colour", "@image", huge.String()), 422).body, "moc velké rozměry")
		contains(t, admin.must(admin.post(p, "use", "colour"), 422).body, "Vyber obrázek")
		contains(t, admin.must(admin.post(p, "use", "default", "@image", outline()), 422).body, "jak se má použít")
		admin.must(admin.post(p, "use", "nesmysl"), 400)
	}
	contains(t, admin.must(admin.post("/admin/instance/logo", "use", "outline", "@image", picture(40, 40)), 422).body, "průhledné pozadí")
	admin.must(admin.post("/admin/instance/logo", "use", "off"), 400)
	admin.must(admin.post("/admin/instance/setup", "use", "default"), 404)
	if st, _ := e.st.Settings(context.Background()); st.Brand != (store.Brand{}) {
		t.Fatalf("a refused upload was stored: %+v", st.Brand)
	}

	for _, kind := range []string{"logo", "mascot", "icon"} {
		use := "outline"
		if kind == "icon" {
			use = "colour"
		}
		admin.must(admin.post("/admin/instance/"+kind, "use", use, "@image", outline()), 303)
	}
	login := guest.must(guest.get("/login"), 200).body
	lacks(t, login, `class="mark"`)
	contains(t, login, "tint-logo", "tint-mascot", "/brand/icon-48", "/brand/touch-180")
	st, _ := e.st.Settings(context.Background())
	css := guest.must(guest.get("/brand.css?v="+e.app.brandVersion(st)), 200)
	contains(t, css.body, ".tint-logo{", ".tint-mascot{", "aspect-ratio:40/40")
	contains(t, css.header.Get("Cache-Control"), "immutable")
	m := manifest()
	if len(m.Icons) != 4 {
		t.Fatalf("%+v", m)
	}
	for _, i := range m.Icons {
		r := guest.must(guest.get(i.Src), 200)
		c, err := png.DecodeConfig(strings.NewReader(r.body))
		if err != nil || fmt.Sprintf("%dx%d", c.Width, c.Height) != i.Sizes || r.header.Get("Content-Type") != "image/png" {
			t.Errorf("%+v: %v %v", i, c, err)
		}
	}
	contains(t, guest.get("/sw.js").body, "/brand/icon-192", "/brand/badge-96")

	// The same image in its own colours, then off, then back.
	admin.must(admin.post("/admin/instance/mascot", "use", "colour"), 303)
	contains(t, guest.get("/login").body, `<img class="mascot" src="/brand/mascot`)
	admin.must(admin.post("/admin/instance/mascot", "use", "off"), 303)
	lacks(t, guest.get("/login").body, `class="mascot`)
	for _, kind := range []string{"logo", "mascot", "icon"} {
		admin.must(admin.post("/admin/instance/"+kind, "use", "default"), 303)
	}
	contains(t, guest.get("/login").body, `<svg`, "/static/icon.svg", `class="mark"`, "Kachana</a>")
	guest.must(guest.get("/brand/mascot"), 404)
	guest.must(guest.get("/brand/icon-192"), 404)
	if after := manifest(); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Errorf("%v\n%v", before, after)
	}
}

func TestCustomCSS(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.get("/admin/instance")
	guest := e.client()
	csp := guest.get("/login").header.Get("Content-Security-Policy")
	for _, bad := range []string{"a{background:url(https://evil.test/x)}", "@import '//evil.test/x.css';", "a{", "a{b:u\\72l(//evil.test)}"} {
		r := admin.must(admin.post("/admin/instance/css", "css", bad, "on", "1"), 422)
		contains(t, r.body, "CSS, řádek 1")
	}
	lacks(t, admin.get("/").body, "/brand/css")
	admin.must(admin.post("/admin/instance/css", "css", ".top { color: red } </style><script>", "on", "1"), 303)
	r := guest.must(guest.get("/login"), 200)
	contains(t, r.body, `<link rel="stylesheet" href="/brand/css?v=`)
	lacks(t, r.body, ".top {")
	if got := r.header.Get("Content-Security-Policy"); got != csp || strings.Contains(got, "unsafe") {
		t.Errorf("CSP: %s", got)
	}
	r = guest.must(guest.get("/brand/css"), 200)
	contains(t, r.header.Get("Content-Type"), "text/css")
	contains(t, r.body, ".top { color: red }")

	// The way out of a broken look: these pages never load it.
	page := admin.must(admin.get("/admin/instance"), 200).body
	lacks(t, page, "/brand/css?")
	contains(t, page, "&lt;/style&gt;&lt;script&gt;")
	to := guest.must(guest.get("/admin/instance"), 303).location
	lacks(t, guest.must(guest.get(to), 200).body, "/brand/css?")
	lacks(t, guest.must(guest.post("/login", "name", "sef", "password", "spatne", "next", "/admin/instance"), 401).body, "/brand/css?")

	admin.must(admin.post("/admin/instance/css", "css", ".top { color: red }"), 303)
	lacks(t, admin.get("/").body, "/brand/css")
	contains(t, admin.get("/admin/instance").body, ".top { color: red }")
	admin.must(admin.post("/admin/instance/css", "css", " ", "on", "1"), 303)
	guest.must(guest.get("/brand/css"), 404)

	// Saving the ordinary settings leaves the look alone.
	admin.must(admin.post("/admin/instance/logo", "use", "colour", "@image", outline()), 303)
	admin.must(admin.post("/admin/instance", "name", "Rybník", "anon_name", "Kapr", "accent", "#112233", "theme", "dark", "lang", "cs"), 303)
	contains(t, admin.get("/").body, `<img class="logo" src="/brand/logo`, `alt="Rybník"`)
}

// The logo in mark.svg is the only drawing of the bird.
func TestDefaultMascotIsTheLogo(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	guest := e.client()
	mark, err := assets.ReadFile("static/mark.svg")
	if err != nil {
		t.Fatal(err)
	}
	_, shape, _ := strings.Cut(string(mark), "<path ")
	drawn := regexp.MustCompile(`(?s)<div class="mascot drawn"[^>]*>(.*?)</div>`)
	shows := func(name, body string, n int) {
		t.Helper()
		all := drawn.FindAllStringSubmatch(body, -1)
		if len(all) != n {
			t.Errorf("%s: %d default mascots, want %d", name, len(all), n)
		}
		for _, m := range all {
			contains(t, m[1], strings.TrimSpace(shape))
		}
	}
	shows("main page", admin.get("/").body, 1)
	shows("login", guest.get("/login").body, 1)
	shows("error", admin.get("/neni").body, 1)
	shows("instance", admin.get("/admin/instance").body, 2) // on black and on white
	lacks(t, guest.get("/brand.css").body, "tint-mascot")
	guest.must(guest.get("/static/mascot.svg"), 404)

	admin.must(admin.post("/admin/instance/mascot", "use", "outline", "@image", outline()), 303)
	shows("own outline", admin.get("/").body, 0)
	contains(t, admin.get("/").body, `class="mascot tint tint-mascot"`)
	contains(t, guest.get("/brand.css").body, ".tint-mascot{")
	admin.must(admin.post("/admin/instance/mascot", "use", "colour", "@image", picture(40, 40)), 303)
	shows("own picture", admin.get("/").body, 0)
	contains(t, admin.get("/").body, `<img class="mascot" src="/brand/mascot`)
	admin.must(admin.post("/admin/instance/mascot", "use", "off"), 303)
	lacks(t, admin.get("/").body, `class="mascot`)
	admin.must(admin.post("/admin/instance/mascot", "use", "default"), 303)
	shows("back to the default", admin.get("/").body, 1)
}

func TestOwnTextInPlaceOfTheLogo(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	mod, user := admin.member("moda", store.RoleMod), admin.member("pepa", store.RoleUser)
	guest := e.client()
	const logo = "/admin/instance/logo"
	hero := func() string {
		_, h, _ := strings.Cut(admin.get("/").body, `<div class="hero">`)
		h, _, _ = strings.Cut(h, "</h1>")
		return h
	}
	contains(t, hero(), ">Kachana</text>")

	admin.must(admin.post(logo, "use", "text", "logo_text", "  Řízek \n tým  "), 303)
	contains(t, hero(), ">Řízek tým</text>", `<span class="sr">Řízek tým</span>`)
	// The name of the instance is as it was everywhere else.
	page := admin.get("/").body
	contains(t, page, "<title>Kachana</title>", `<a class="brand" href="/">Řízek tým</a>`)
	contains(t, guest.get("/login").body, "Přihlášení · Kachana</title>", ">Řízek tým</a>")
	contains(t, guest.get("/manifest.webmanifest").body, `"Kachana"`)
	lacks(t, guest.get("/manifest.webmanifest").body, "Řízek")
	form := admin.get("/admin/instance").body
	contains(t, form, `value="text" checked`, `name="logo_text" value="Řízek tým"`, `name="name" value="Kachana"`)
	contains(t, admin.get("/admin/log").body, "Vlastní text místo loga", "Řízek tým")

	// It is a text and nothing else.
	admin.must(admin.post(logo, "use", "text", "logo_text", "<script>alert(1)</script>"), 303)
	contains(t, hero(), "&lt;script&gt;")
	lacks(t, admin.get("/").body, "<script>alert")
	lacks(t, admin.get("/admin/instance").body, "<script>alert")
	admin.must(admin.post(logo, "use", "text", "logo_text", "a\u202eb\x00c"), 303)
	contains(t, hero(), ">abc</text>")
	r := admin.must(admin.post(logo, "use", "text", "logo_text", strings.Repeat("ž", maxLogoText+1)), 422)
	contains(t, r.body, "Limit je 40 znaků", strings.Repeat("ž", maxLogoText+1))
	contains(t, hero(), ">abc</text>")

	// An uploaded picture waits while the text is used, and so does the text.
	admin.must(admin.post(logo, "use", "colour", "logo_text", "abc", "@image", picture(90, 30)), 303)
	contains(t, hero(), `<img class="logo"`)
	contains(t, admin.get("/admin/instance").body, `value="colour" data-own checked`, `name="logo_text" value="abc"`)
	admin.must(admin.post(logo, "use", "text", "logo_text", "abc", "@image", picture(90, 30)), 422)
	admin.must(admin.post(logo, "use", "text", "logo_text", "abc"), 303)
	contains(t, hero(), ">abc</text>")
	admin.must(admin.post(logo, "use", "colour", "logo_text", "abc"), 303) // without a new upload
	contains(t, hero(), `<img class="logo"`)
	for _, nothing := range []string{"", " \t ", "\u200b", "\u0301"} {
		admin.must(admin.post(logo, "use", "text", "logo_text", "abc"), 303)
		admin.must(admin.post(logo, "use", "text", "logo_text", nothing), 303)
		contains(t, hero(), ">Kachana</text>")
	}
	admin.must(admin.post(logo, "use", "text", "logo_text", "abc"), 303)
	admin.must(admin.post(logo, "use", "default", "logo_text", "abc"), 303)
	contains(t, hero(), ">Kachana</text>")
	contains(t, admin.get("/admin/log").body, "Vypnutí vlastního textu")

	preview := admin.must(admin.get("/admin/instance/wordmark?text=%3Cb%3E+A"), 200).body
	contains(t, preview, `<svg class="wordmark"`, "&lt;b&gt; A")
	contains(t, admin.get("/admin/instance/wordmark?text=").body, ">Kachana<")
	admin.must(admin.get("/admin/instance/wordmark?text="+strings.Repeat("x", 41)), 400)
	for _, c := range []*client{mod, user} {
		c.must(c.post(logo, "use", "text", "logo_text", "moje"), 403)
		c.must(c.get("/admin/instance/wordmark?text=x"), 403)
	}
	contains(t, hero(), ">Kachana</text>")
}

func TestSetupOffersOwnText(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	if err := e.st.SetSetup(t.Context(), "look"); err != nil {
		t.Fatal(err)
	}
	contains(t, admin.get("/setup/look").body, `name="logo_text"`)
	look := []string{"name", "Kvákal", "anon_name", "Někdo", "accent", "#e5b800", "theme", "dark", "lang", "cs", "logo_text"}
	contains(t, admin.must(admin.post("/setup/look", append(look, strings.Repeat("x", 41))...), 422).body, "Limit je 40", "Kvákal")
	admin.must(admin.post("/setup/look", append(look, "Rybník")...), 303)
	contains(t, admin.get("/").body, "<title>Kvákal</title>", ">Rybník</text>")
	admin.must(admin.post("/setup/look", append(look, " ")...), 303)
	contains(t, admin.get("/").body, ">Kvákal</text>")
}
