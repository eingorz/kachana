package media

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
)

// drawing is a w×h transparent image with a filled box in it.
func drawing(w, h int, box image.Rectangle, c color.Color) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, box, image.NewUniform(c), image.Point{}, draw.Src)
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.Bytes()
}

func TestBrand(t *testing.T) {
	bird := drawing(400, 300, image.Rect(100, 50, 200, 250), color.Black)
	f, err := Brand(bytes.NewReader(bird), true)
	if err != nil || f.Width != 100 || f.Height != 200 || f.Mime != "image/png" {
		t.Errorf("margins stayed: %dx%d %s %v", f.Width, f.Height, f.Mime, err)
	}
	// Only partly transparent, so that the crop is not opaque.
	soft := drawing(60, 60, image.Rect(0, 0, 60, 60), color.NRGBA{0, 0, 0, 128})
	if _, err := Brand(bytes.NewReader(soft), true); err != nil {
		t.Error(err)
	}
	photo := jpegWithEXIF(6)
	f, err = Brand(bytes.NewReader(photo), false)
	if err != nil || bytes.Contains(f.Data, []byte("GPS-TAJNA")) || f.Width != 40 {
		t.Errorf("photo: %d %v", f.Width, err)
	}
	var solid, jpg, anim, huge bytes.Buffer
	png.Encode(&solid, image.NewGray(image.Rect(0, 0, 9, 9)))
	jpeg.Encode(&jpg, image.NewGray(image.Rect(0, 0, 9, 9)), nil)
	gif.Encode(&anim, image.NewPaletted(image.Rect(0, 0, 9, 9), color.Palette{color.Black}), nil)
	png.Encode(&huge, image.NewGray(image.Rect(0, 0, 9000, 6000)))
	for name, c := range map[string]struct {
		data    []byte
		outline bool
		want    error
	}{
		"opaque outline": {solid.Bytes(), true, ErrOpaque},
		"JPEG outline":   {jpg.Bytes(), true, ErrOpaque},
		"empty":          {drawing(9, 9, image.Rectangle{}, color.Black), false, ErrEmpty},
		"SVG":            {[]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), false, ErrType},
		"XML":            {[]byte(`<?xml version="1.0"?><svg/>`), true, ErrType},
		"HTML":           {[]byte("<!doctype html><script>alert(1)</script>"), false, ErrType},
		"GIF":            {anim.Bytes(), false, ErrType},
		"fake":           {[]byte("\x89PNG\r\n\x1a\n" + strings.Repeat("<script>", 50)), false, ErrBroken},
		"cut":            {bird[:len(bird)/2], false, ErrBroken},
		"huge":           {huge.Bytes(), false, ErrPixels},
	} {
		if _, err := Brand(bytes.NewReader(c.data), c.outline); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
		if _, err := Icons(bytes.NewReader(c.data)); !c.outline && !errors.Is(err, c.want) {
			t.Errorf("icon from %s: %v, want %v", name, err, c.want)
		}
	}
	// Something after the end of a real image does not survive.
	f, err = Brand(bytes.NewReader(append(bytes.Clone(bird), "<script>"...)), false)
	if err != nil || bytes.Contains(f.Data, []byte("<script>")) {
		t.Errorf("appended data: %v", err)
	}
}

func TestIcons(t *testing.T) {
	sizes := map[string]int{"icon-48": 48, "icon-192": 192, "icon-512": 512, "maskable-192": 192, "maskable-512": 512, "touch-180": 180}
	for _, c := range []struct {
		name  string
		data  []byte
		bg    color.NRGBA
		badge bool
	}{
		{"black drawing", drawing(300, 200, image.Rect(10, 10, 150, 60), color.Black), iconLight, true},
		{"white drawing", drawing(300, 200, image.Rect(10, 10, 60, 150), color.White), iconDark, true},
		{"photo", jpegWithEXIF(1), color.NRGBA{}, false},
	} {
		if c.badge { // leave a transparent hole, a full box counts as a photo
			img, _ := png.Decode(bytes.NewReader(c.data))
			n := image.NewNRGBA(img.Bounds())
			draw.Draw(n, n.Bounds(), img, image.Point{}, draw.Src)
			n.Set(20, 20, color.Transparent)
			var b bytes.Buffer
			png.Encode(&b, n)
			c.data = b.Bytes()
		}
		files, err := Icons(bytes.NewReader(c.data))
		if err != nil {
			t.Fatal(c.name, err)
		}
		if _, ok := files["badge-96"]; ok != c.badge {
			t.Errorf("%s: badge %v", c.name, ok)
		}
		for name, side := range sizes {
			img, err := png.Decode(bytes.NewReader(files[name].Data))
			if err != nil || img.Bounds() != image.Rect(0, 0, side, side) {
				t.Fatalf("%s %s: %v", c.name, name, err)
			}
			if !opaque(img) {
				t.Errorf("%s %s is transparent", c.name, name)
			}
			if !c.badge || !strings.HasPrefix(name, "maskable") {
				continue
			}
			// Outside the safe circle there is nothing but the background.
			for y := range side {
				for x := range side {
					dx, dy := float64(x)+.5-float64(side)/2, float64(y)+.5-float64(side)/2
					if dx*dx+dy*dy > .165*float64(side*side) && color.NRGBAModel.Convert(img.At(x, y)) != c.bg {
						t.Fatalf("%s %s: drawing at %d,%d would be cut off", c.name, name, x, y)
					}
				}
			}
		}
	}
}

func TestDark(t *testing.T) {
	box := func(c color.Color) []byte { return drawing(200, 100, image.Rect(20, 20, 60, 80), c) }
	framed := func(back, front color.Color) []byte {
		img := image.NewNRGBA(image.Rect(0, 0, 200, 100))
		draw.Draw(img, img.Bounds(), image.NewUniform(back), image.Point{}, draw.Src)
		draw.Draw(img, image.Rect(60, 30, 140, 70), image.NewUniform(front), image.Point{}, draw.Src)
		var b bytes.Buffer
		png.Encode(&b, img)
		return b.Bytes()
	}
	// The invisible pixels are white.
	hidden := image.NewNRGBA(image.Rect(0, 0, 100, 100))
	for i := 0; i < len(hidden.Pix); i += 4 {
		copy(hidden.Pix[i:], []byte{255, 255, 255, 0})
	}
	for i := range 100 {
		hidden.Set(i, i, color.Black)
	}
	var sly bytes.Buffer
	png.Encode(&sly, hidden)
	for name, c := range map[string]struct {
		data []byte
		want bool
	}{
		"black drawing":       {box(color.Black), true},
		"white drawing":       {box(color.White), false},
		"dark blue":           {box(color.NRGBA{20, 40, 160, 255}), true},
		"yellow":              {box(color.NRGBA{229, 184, 0, 255}), false},
		"black on white":      {framed(color.White, color.Black), true},
		"white on black":      {framed(color.Black, color.White), false},
		"hidden white pixels": {sly.Bytes(), true},
	} {
		f, err := Brand(bytes.NewReader(c.data), false)
		if err != nil {
			t.Fatal(name, err)
		}
		for what, data := range map[string][]byte{"upload": c.data, "stored": f.Data} {
			if got, err := Dark(bytes.NewReader(data)); err != nil || got != c.want {
				t.Errorf("%s, %s: %v, %v", name, what, got, err)
			}
		}
	}
	if _, err := Dark(bytes.NewReader([]byte("<svg/>"))); !errors.Is(err, ErrType) {
		t.Error(err)
	}
}
