package media

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"

	"golang.org/x/image/draw"
)

// jpegWithEXIF is 80×40, red on the left and blue on the right.
func jpegWithEXIF(orientation uint16) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 80, 40))
	for y := range 40 {
		for x := range 80 {
			c := color.RGBA{255, 0, 0, 255}
			if x >= 40 {
				c = color.RGBA{0, 0, 255, 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	jpeg.Encode(&b, img, nil)
	tiff := []byte("II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00")
	tiff = binary.LittleEndian.AppendUint16(tiff, orientation)
	tiff = append(tiff, 0, 0, 0, 0, 0, 0)
	seg := append([]byte("Exif\x00\x00"), tiff...)
	seg = append(seg, "GPS-TAJNA-POLOHA"...)
	out := []byte{0xFF, 0xD8, 0xFF, 0xE1}
	out = binary.BigEndian.AppendUint16(out, uint16(len(seg)+2))
	out = append(out, seg...)
	return append(out, b.Bytes()[2:]...)
}

func TestEXIFRemovedRotationKept(t *testing.T) {
	im, err := Process(bytes.NewReader(jpegWithEXIF(6))) // shot on its side: rotate 90° clockwise
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []File{im.Full, im.Thumb} {
		if bytes.Contains(f.Data, []byte("GPS-TAJNA")) || bytes.Contains(f.Data, []byte("Exif")) {
			t.Error("metadata survived")
		}
		got, err := jpeg.Decode(bytes.NewReader(f.Data))
		if err != nil {
			t.Fatal(err)
		}
		if b := got.Bounds(); b.Dx() != 40 || b.Dy() != 80 {
			t.Fatalf("size %v", b)
		}
		r, _, bl, _ := got.At(20, 10).RGBA()
		r2, _, bl2, _ := got.At(20, 70).RGBA()
		if r < bl || r2 > bl2 {
			t.Error("rotated the wrong way: red belongs on top")
		}
	}
}

func TestOrientations(t *testing.T) {
	// Where the top left pixel of a 3×2 image ends up.
	want := map[int]image.Point{1: {0, 0}, 2: {2, 0}, 3: {2, 1}, 4: {0, 1}, 5: {0, 0}, 6: {1, 0}, 7: {1, 2}, 8: {0, 2}}
	for o, p := range want {
		src := image.NewRGBA(image.Rect(0, 0, 3, 2))
		src.SetRGBA(0, 0, color.RGBA{255, 0, 0, 255})
		if r, _, _, _ := orient(src, o).At(p.X, p.Y).RGBA(); r == 0 {
			t.Errorf("orientation %d", o)
		}
	}
}

func TestRefused(t *testing.T) {
	var big bytes.Buffer
	png.Encode(&big, image.NewGray(image.Rect(0, 0, 9000, 6000)))
	// The header claims 60000×60000, the data is tiny.
	bomb := []byte("GIF89a\x60\xEA\x60\xEA\x00\x00\x00\x2C\x00\x00\x00\x00\x01\x00\x01\x00\x00\x02\x02\x44\x01\x00\x3B")
	broken := jpegWithEXIF(1)[:200]
	for name, c := range map[string]struct {
		data []byte
		want error
	}{
		"svg":     {[]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), ErrType},
		"html":    {[]byte("<html><script>alert(1)</script>"), ErrType},
		"pixels":  {big.Bytes(), ErrPixels},
		"bomb":    {bomb, ErrPixels},
		"bytes":   {make([]byte, MaxBytes+1), ErrBytes},
		"broken":  {broken, ErrBroken},
		"webp":    {append([]byte("RIFF\x00\x00\x00\x00WEBPVP8X\x0a\x00\x00\x00\x02"), make([]byte, 30)...), ErrAnimated},
		"nothing": {nil, ErrType},
	} {
		if _, err := Process(bytes.NewReader(c.data)); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", name, err, c.want)
		}
	}
}

func TestAnimatedGIFKeepsFrames(t *testing.T) {
	g := &gif.GIF{}
	for i := range 3 {
		p := image.NewPaletted(image.Rect(0, 0, 30, 20), color.Palette{color.Black, color.White})
		p.SetColorIndex(i, i, 1)
		g.Image, g.Delay = append(g.Image, p), append(g.Delay, 10)
	}
	var b bytes.Buffer
	gif.EncodeAll(&b, g)
	im, err := Process(bytes.NewReader(b.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	out, err := gif.DecodeAll(bytes.NewReader(im.Full.Data))
	if err != nil || len(out.Image) != 3 {
		t.Fatalf("frames: %v", err)
	}
}

// fields is a w×h photo of 4×3 coloured fields, as people are to see it.
func fields(w, h int) *image.YCbCr {
	m := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
	for y := range h {
		for x := range w {
			c := fieldColor(x*4/w, y*3/h)
			m.Y[m.YOffset(x, y)], m.Cb[m.COffset(x, y)], m.Cr[m.COffset(x, y)] = c.Y, c.Cb, c.Cr
		}
	}
	return m
}

func fieldColor(i, j int) color.YCbCr {
	return color.YCbCr{Y: uint8(70 + 15*i + 20*j), Cb: uint8(60 + 40*i), Cr: uint8(80 + 45*j)}
}

// withEXIF puts an orientation and a place into a JPEG.
func withEXIF(b []byte, orientation byte) []byte {
	seg := append([]byte("Exif\x00\x00II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00"), orientation, 0, 0, 0, 0, 0, 0, 0)
	seg = append(seg, "GPS-TAJNA-POLOHA"...)
	out := binary.BigEndian.AppendUint16([]byte{0xFF, 0xD8, 0xFF, 0xE1}, uint16(len(seg)+2))
	return append(append(out, seg...), b[2:]...)
}

func TestFullSizeIsKept(t *testing.T) {
	for size, turns := range map[image.Point][]byte{{4000, 3000}: {1, 6}, {800, 3000}: {8}, {1001, 999}: {1, 2, 3, 4, 5, 6, 7, 8}} {
		for _, o := range turns {
			var b bytes.Buffer
			if err := jpeg.Encode(&b, stored(fields(size.X, size.Y), int(o)), &jpeg.Options{Quality: 95}); err != nil {
				t.Fatal(err)
			}
			im, err := Process(bytes.NewReader(withEXIF(b.Bytes(), o)))
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(im.Full.Data, []byte("TAJNA")) || bytes.Contains(im.Full.Data, []byte("Exif")) {
				t.Error("metadata survived")
			}
			got, err := jpeg.Decode(bytes.NewReader(im.Full.Data))
			if err != nil {
				t.Fatal(err)
			}
			if got.Bounds().Size() != size || im.Full.Width != size.X || im.Full.Height != size.Y || max(im.Thumb.Width, im.Thumb.Height) != thumbSide {
				t.Fatalf("%v, orientation %d: %v, thumb %d×%d", size, o, got.Bounds(), im.Thumb.Width, im.Thumb.Height)
			}
			small, _, err := image.Decode(bytes.NewReader(im.Thumb.Data))
			if err != nil {
				t.Fatal(err)
			}
			for j := range 3 {
				for i := range 4 {
					for _, m := range []image.Image{got, small} {
						if c := m.At(m.Bounds().Dx()*(2*i+1)/8, m.Bounds().Dy()*(2*j+1)/6); !near(c, fieldColor(i, j)) {
							t.Errorf("%v, orientation %d, field %d,%d: %v", size, o, i, j, c)
						}
					}
				}
			}
		}
	}
}

// Every kind of image turns the same as pixel by pixel.
func TestTurningInPlace(t *testing.T) {
	kinds := map[string]func(image.Rectangle) draw.Image{
		"RGBA": func(r image.Rectangle) draw.Image { return image.NewRGBA(r) }, "NRGBA": func(r image.Rectangle) draw.Image { return image.NewNRGBA(r) },
		"RGBA64": func(r image.Rectangle) draw.Image { return image.NewRGBA64(r) }, "NRGBA64": func(r image.Rectangle) draw.Image { return image.NewNRGBA64(r) },
		"Gray": func(r image.Rectangle) draw.Image { return image.NewGray(r) }, "Gray16": func(r image.Rectangle) draw.Image { return image.NewGray16(r) },
		"CMYK": func(r image.Rectangle) draw.Image { return image.NewCMYK(r) },
	}
	place := func(o, x, y, w, h int) (int, int) {
		switch o {
		case 2:
			return w - 1 - x, y
		case 3:
			return w - 1 - x, h - 1 - y
		case 4:
			return x, h - 1 - y
		case 5:
			return y, x
		case 6:
			return h - 1 - y, x
		case 7:
			return h - 1 - y, w - 1 - x
		case 8:
			return y, w - 1 - x
		}
		return x, y
	}
	compare := func(name string, o int, was []color.Color, w, h int, got image.Image) {
		t.Helper()
		gw, gh := w, h
		if o >= 5 {
			gw, gh = h, w
		}
		if got.Bounds().Dx() != gw || got.Bounds().Dy() != gh {
			t.Fatalf("%s, orientation %d: %v", name, o, got.Bounds())
		}
		for y := range h {
			for x := range w {
				dx, dy := place(o, x, y, w, h)
				if c := got.At(got.Bounds().Min.X+dx, got.Bounds().Min.Y+dy); c != was[y*w+x] {
					t.Fatalf("%s %d×%d, orientation %d, pixel %d,%d: %v, want %v", name, w, h, o, x, y, c, was[y*w+x])
				}
			}
		}
	}
	all := func(m image.Image) (out []color.Color) {
		b := m.Bounds()
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				out = append(out, m.At(x, y))
			}
		}
		return
	}
	// Parts of a larger image, at even and odd places.
	for _, r := range []image.Rectangle{image.Rect(0, 0, 7, 5), image.Rect(2, 3, 9, 7), image.Rect(1, 1, 2, 9), image.Rect(3, 2, 11, 10), image.Rect(4, 4, 5, 5)} {
		for o := 1; o <= 8; o++ {
			for name, make := range kinds {
				m := make(image.Rect(0, 0, 12, 11))
				for y := range 11 {
					for x := range 12 {
						m.Set(x, y, color.NRGBA{uint8(x * 20), uint8(y * 20), uint8(x*y + 3), 255})
					}
				}
				sub := m.(interface {
					SubImage(image.Rectangle) image.Image
				}).SubImage(r)
				was := all(sub)
				compare(name, o, was, r.Dx(), r.Dy(), orient(sub, o))
			}
			for _, ratio := range []image.YCbCrSubsampleRatio{image.YCbCrSubsampleRatio444, image.YCbCrSubsampleRatio422, image.YCbCrSubsampleRatio420, image.YCbCrSubsampleRatio440} {
				m := image.NewNYCbCrA(image.Rect(0, 0, 12, 11), ratio)
				for i := range m.Y {
					m.Y[i], m.A[i] = uint8(i), uint8(i*3)
				}
				for i := range m.Cb {
					m.Cb[i], m.Cr[i] = uint8(i*7), uint8(255-i*5)
				}
				sub := m.SubImage(r).(*image.NYCbCrA)
				was := all(&sub.YCbCr)
				plain := image.NewYCbCr(image.Rect(0, 0, 12, 11), ratio)
				copy(plain.Y, m.Y)
				copy(plain.Cb, m.Cb)
				copy(plain.Cr, m.Cr)
				compare(ratio.String(), o, was, r.Dx(), r.Dy(), orient(plain.SubImage(r), o))
				was = all(sub)
				compare("A "+ratio.String(), o, was, r.Dx(), r.Dy(), orient(sub, o))
			}
		}
	}
	// One without a name for its turned shape takes the longer way.
	m := image.NewYCbCr(image.Rect(0, 0, 9, 6), image.YCbCrSubsampleRatio411)
	if b := orient(m, 6).Bounds(); b.Dx() != 6 || b.Dy() != 9 {
		t.Error(b)
	}
}

func TestOutputIsLimited(t *testing.T) {
	o := &output{max: 3 << 20}
	var want []byte
	for i := range 2500 {
		p := bytes.Repeat([]byte{byte(i)}, 1000)
		if _, err := o.Write(p); err != nil {
			t.Fatal(err)
		}
		want = append(want, p...)
	}
	if !bytes.Equal(o.bytes(), want) {
		t.Error("the parts do not fit together")
	}
	if _, err := o.Write(make([]byte, 1<<20)); !errors.Is(err, errOutput) {
		t.Error(err)
	}
}
