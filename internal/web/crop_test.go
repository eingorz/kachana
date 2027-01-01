package web

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/eingorz/kachana/internal/store"
)

func TestUploadsAreCropped(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	// Left half red, right half blue.
	img := image.NewNRGBA(image.Rect(0, 0, 200, 100))
	for y := range 100 {
		for x := range 200 {
			img.Set(x, y, map[bool]color.NRGBA{true: {255, 0, 0, 255}, false: {0, 0, 255, 255}}[x < 100])
		}
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	avatar := func() color.NRGBA {
		t.Helper()
		u, err := e.st.UserByName(context.Background(), "sef")
		if err != nil {
			t.Fatal(err)
		}
		f, _, err := e.st.OpenFile(context.Background(), u.AvatarKey, false)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		img, _, err := image.Decode(f)
		if err != nil || img.Bounds().Dx() != store.AvatarSide {
			t.Fatal(err)
		}
		return color.NRGBAModel.Convert(img.At(20, 100)).(color.NRGBA)
	}
	settings := func(crop string) response {
		return admin.post("/settings", "accent_default", "1", "crop", crop, "@avatar", b.String())
	}
	admin.must(settings("100,0,100,200,100"), 303)
	if c := avatar(); c.B < 200 || c.R > 50 {
		t.Errorf("the right half was chosen, got %v", c)
	}
	admin.must(settings(""), 303) // as without scripts: the middle
	if c := avatar(); c.R < 200 {
		t.Errorf("the middle starts red, got %v", c)
	}
	for _, bad := range []string{"x", "0,0,100", "150,0,100,200,100", "0,0,100,100,200", "0,0,-5,200,100"} {
		contains(t, admin.must(settings(bad), 422).body, "Výřez nesedí")
		contains(t, admin.must(admin.post("/admin/reactions", "name", "spatna", "position", "9", "crop", bad, "@image", b.String()), 422).body, "Výřez nesedí")
	}
	if c := avatar(); c.R < 200 {
		t.Error("a refused crop changed the avatar")
	}

	webp, err := os.ReadFile("../media/testdata/animated.webp")
	if err != nil {
		t.Fatal(err)
	}
	admin.must(admin.post("/admin/reactions", "name", "modra", "position", "9", "crop", "100,0,100,200,100", "@image", b.String()), 303)
	admin.must(admin.post("/admin/reactions", "name", "cela", "position", "10", "@image", b.String()), 303)
	admin.must(admin.post("/admin/reactions", "name", "webp", "position", "11", "@image", string(webp)), 303)
	list, err := e.st.Reactions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, r := range list {
		f, mime, err := e.st.OpenFile(context.Background(), r.Key, false)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(f)
		f.Close()
		switch r.Name {
		case "modra", "cela":
			img, _, err := image.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			want, blue := image.Pt(100, 100), uint32(0xffff)
			if r.Name == "cela" {
				want, blue = image.Pt(128, 64), 0
			}
			if _, _, b, _ := img.At(5, 30).RGBA(); img.Bounds().Size() != want || b != blue {
				t.Errorf("%s: %v, blue %d", r.Name, img.Bounds(), b)
			}
			seen++
		case "webp":
			if mime != "image/webp" || strings.Count(string(data), "ANMF") != 3 {
				t.Errorf("%s with %d frames", mime, strings.Count(string(data), "ANMF"))
			}
			seen++
		}
	}
	if seen != 3 {
		t.Errorf("%d reactions found", seen)
	}
	for _, p := range []string{"/settings", "/admin/reactions"} {
		contains(t, admin.get(p).body, `id="cropper"`, `name="crop"`, "data-crop=")
	}
}
