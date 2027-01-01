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

func TestLargeImageIsShrunk(t *testing.T) {
	var b bytes.Buffer
	png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 4000, 1000)))
	im, err := Process(bytes.NewReader(b.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if im.Full.Width != fullSide || im.Full.Height != 640 || im.Thumb.Width != thumbSide {
		t.Errorf("full %d×%d, thumb %d", im.Full.Width, im.Full.Height, im.Thumb.Width)
	}
}
