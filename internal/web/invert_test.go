package web

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"net/url"
	"strings"
	"testing"

	"github.com/eingorz/kachana/internal/store"
)

// cross is a drawing in the middle of a picture with the background.
func cross(back, front color.Color) string {
	img := image.NewNRGBA(image.Rect(0, 0, 80, 40))
	draw.Draw(img, img.Bounds(), image.NewUniform(back), image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(35, 5, 45, 35), image.NewUniform(front), image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(10, 15, 70, 25), image.NewUniform(front), image.Point{}, draw.Src)
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.String()
}

func TestInvertedLogoAndMascot(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	guest := e.client()
	asset := func(kind string) store.Asset {
		t.Helper()
		st, err := e.st.Settings(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return map[string]store.Asset{"logo": st.Brand.Logo, "mascot": st.Brand.Mascot}[kind]
	}
	for _, c := range []*client{admin.member("pepa", store.RoleUser), admin.member("moda", store.RoleMod)} {
		for _, kind := range []string{"logo", "mascot"} {
			c.must(c.post("/admin/instance/"+kind, "use", "invert", "@image", cross(color.Transparent, color.Black)), 403)
		}
	}
	for _, kind := range []string{"logo", "mascot"} {
		p := "/admin/instance/" + kind
		contains(t, admin.must(admin.post(p, "use", "invert"), 422).body, "Vyber obrázek")
		admin.must(admin.post(p, "use", "invert", "invert", "zelený", "@image", cross(color.Transparent, color.Black)), 400)
		if asset(kind).Set() {
			t.Fatal("a refused upload was stored")
		}
		for _, v := range []struct {
			back, front color.Color
			want        string
		}{
			{color.Transparent, color.White, "light"}, {color.White, color.Black, "dark"}, {color.Black, color.White, "light"},
			{color.Transparent, color.NRGBA{229, 184, 0, 255}, "light"}, {color.Transparent, color.Black, "dark"},
		} {
			admin.must(admin.post(p, "use", "invert", "invert", "auto", "@image", cross(v.back, v.front)), 303)
			if a := asset(kind); a.Invert != v.want || a.Chosen || a.Outline {
				t.Errorf("%s %v on %v: %+v", kind, v.front, v.back, a)
			}
		}
		// Everybody gets it, also without a login, and there is one file.
		img := `<img class="` + kind + ` invert-dark" src="/brand/` + kind + `?v=` + asset(kind).Version
		for _, path := range []string{"/login", "/invite/spatny"} {
			contains(t, guest.get(path).body, img)
		}
		contains(t, admin.get("/").body, img)
		contains(t, admin.get("/neni").body, img)
		file := guest.must(guest.get("/brand/"+kind), 200).body

		// The guess can be changed, and the picture survives all of it.
		admin.must(admin.post(p, "use", "invert", "invert", "light"), 303)
		if a := asset(kind); a.Invert != "light" || !a.Chosen {
			t.Errorf("%+v", a)
		}
		page := admin.get("/admin/instance").body
		contains(t, page, kind+" invert-light", `value="invert" checked`, `<option value="light" selected>`)
		for _, use := range []string{"colour", "outline", "invert"} {
			admin.must(admin.post(p, "use", use), 303)
		}
		if a := asset(kind); a.Invert != "dark" || a.Chosen {
			t.Errorf("back to the guess: %+v", a)
		}
		if guest.get("/brand/"+kind).body != file {
			t.Errorf("%s: the picture has changed", kind)
		}
		admin.must(admin.post(p, "use", "colour"), 303)
		lacks(t, guest.get("/login").body, "invert-")
	}
	admin.must(admin.post("/admin/instance/logo", "use", "invert"), 303)
	admin.must(admin.post("/admin/instance/logo", "use", "text", "logo_text", "Rybník"), 303)
	lacks(t, guest.get("/login").body, "invert-")
	admin.must(admin.post("/admin/instance/logo", "use", "invert"), 303)
	contains(t, guest.get("/login").body, "logo invert-dark")
	admin.must(admin.post("/admin/instance/icon", "use", "invert", "@image", outline()), 400)
	contains(t, guest.get("/login").header.Get("Content-Security-Policy"), "style-src 'self';")

	// Saving the same again is no entry in the log.
	n := strings.Count(admin.get("/admin/log").body, "Změna loga")
	admin.must(admin.post("/admin/instance/logo", "use", "invert"), 303)
	if m := strings.Count(admin.get("/admin/log").body, "Změna loga"); m != n {
		t.Errorf("%d entries, then %d", n, m)
	}
	admin.must(admin.post("/admin/instance/logo", "use", "invert", "invert", "light"), 303)
	if m := strings.Count(admin.get("/admin/log").body, "Změna loga"); m != n+1 {
		t.Errorf("%d entries, then %d", n, m)
	}
}

func TestInvertedMascotInSetup(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.client()
	u, _ := url.Parse(e.app.SetupURL())
	admin.must(admin.post(u.RequestURI(), "name", "sef", "password", pw, "password2", pw), 303)
	admin.get("/setup/look")
	admin.must(admin.post("/setup/look", "name", "K", "anon_name", "A", "accent", "#7aa2f7", "theme", "dark", "lang", "cs"), 303)
	contains(t, admin.get("/setup/mascot").body, `value="invert"`, `name="invert"`)
	admin.must(admin.post("/setup/mascot", "use", "invert", "@image", cross(color.White, color.Black)), 303)
	contains(t, admin.get("/setup/mascot").body, "mascot invert-dark")
}
