package media

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"os"
	"testing"
)

// field is the colour of one of 4×3 fields; every other one is transparent.
func field(i, j int) color.NRGBA {
	c := color.NRGBA{uint8(60 * i), uint8(100 * j), 200, 255}
	if (i+j)%2 == 1 {
		c.A = 0
	}
	return c
}

const cell = 50

// seen is the picture people see, 200×150.
func seen() *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, 4*cell, 3*cell))
	for y := range 3 * cell {
		for x := range 4 * cell {
			img.SetNRGBA(x, y, field(x/cell, y/cell))
		}
	}
	return img
}

// stored turns the picture so that the orientation o brings it back.
func stored(img image.Image, o int) image.Image {
	return orient(img, map[int]int{1: 1, 2: 2, 3: 3, 4: 4, 5: 5, 6: 8, 7: 7, 8: 6}[o])
}

func near(a, b color.Color) bool {
	x, y := color.NRGBAModel.Convert(a).(color.NRGBA), color.NRGBAModel.Convert(b).(color.NRGBA)
	if x.A < 8 && y.A < 8 {
		return true
	}
	d := func(a, b uint8) bool { return max(a, b)-min(a, b) < 8 }
	return d(x.R, y.R) && d(x.G, y.G) && d(x.B, y.B) && d(x.A, y.A)
}

func TestCropFollowsOrientation(t *testing.T) {
	// The square over the fields (1..2, 1..2).
	crop := Crop{cell, cell, 2 * cell, 4 * cell, 3 * cell}
	for o := 1; o <= 8; o++ {
		cut, err := crop.cut(stored(seen(), o), o)
		if err != nil {
			t.Fatal(o, err)
		}
		got := orient(cut, o)
		for j := range 2 {
			for i := range 2 {
				at := got.Bounds().Min.Add(image.Pt(i*cell+cell/2, j*cell+cell/2))
				if c := got.At(at.X, at.Y); !near(c, field(i+1, j+1)) {
					t.Errorf("orientation %d, field %d,%d: %v", o, i, j, c)
				}
			}
		}
	}
}

func TestStickerAndAvatarAreCropped(t *testing.T) {
	var b bytes.Buffer
	png.Encode(&b, seen())
	crop := &Crop{2 * cell, 0, 2 * cell, 4 * cell, 3 * cell}
	for name, make := range map[string]func() (*Image, error){
		"sticker": func() (*Image, error) { return Sticker(bytes.NewReader(b.Bytes()), crop) },
		"avatar":  func() (*Image, error) { return Square(bytes.NewReader(b.Bytes()), 192, crop) },
	} {
		im, err := make()
		if err != nil {
			t.Fatal(name, err)
		}
		img, err := png.Decode(bytes.NewReader(im.Full.Data))
		if err != nil {
			t.Fatal(name, err)
		}
		n := img.Bounds().Dx()
		if n != img.Bounds().Dy() {
			t.Errorf("%s: %v", name, img.Bounds())
		}
		for j := range 2 {
			for i := range 2 {
				if c := img.At(i*n/2+n/4, j*n/2+n/4); !near(c, field(i+2, j)) {
					t.Errorf("%s, field %d,%d: %v", name, i, j, c)
				}
			}
		}
	}
	// Without a crop a reaction stays whole.
	im, err := Sticker(bytes.NewReader(b.Bytes()), nil)
	if err != nil || im.Full.Width != 128 || im.Full.Height != 96 {
		t.Errorf("%+v %v", im.Full.Width, err)
	}
}

func TestExtremeShapesCrop(t *testing.T) {
	for _, s := range []image.Point{{3000, 1}, {1, 3000}, {1, 1}, {5, 7}} {
		var b bytes.Buffer
		png.Encode(&b, image.NewRGBA(image.Rect(0, 0, s.X, s.Y)))
		n := min(s.X, s.Y)
		for _, c := range []*Crop{nil, {s.X - n, s.Y - n, n, s.X, s.Y}} {
			if im, err := Square(bytes.NewReader(b.Bytes()), 192, c); err != nil || im.Full.Width != 192 {
				t.Errorf("%v %v: %v", s, c, err)
			}
			if _, err := Sticker(bytes.NewReader(b.Bytes()), c); err != nil {
				t.Errorf("%v %v: %v", s, c, err)
			}
		}
	}
}

func TestBadCrops(t *testing.T) {
	for _, s := range []string{"1", "1,2,3,4", "a,0,1,2,2", "0,0,0,5,5", "-1,0,1,5,5", "3,0,3,5,5", "0,3,3,5,5",
		"0,0,9223372036854775807,1,1", "99999999999999999999,0,1,1,1", "0,0,1,5,5,5", "20000,0,20000,20000,20000", " 0,0,1,5,5"} {
		if c, err := ParseCrop(s); !errors.Is(err, ErrCrop) {
			t.Errorf("%q: %v %v", s, c, err)
		}
	}
	if c, err := ParseCrop("1,2,3,40,50"); err != nil || *c != (Crop{1, 2, 3, 40, 50}) {
		t.Error(c, err)
	}
	// Numbers that belong to another image.
	var b bytes.Buffer
	png.Encode(&b, seen())
	for _, c := range []*Crop{{0, 0, 10, 150, 200}, {0, 0, 10, 5000, 5000}} {
		if _, err := Square(bytes.NewReader(b.Bytes()), 192, c); !errors.Is(err, ErrCrop) {
			t.Error(err)
		}
		if _, err := Sticker(bytes.NewReader(b.Bytes()), c); !errors.Is(err, ErrCrop) {
			t.Error(err)
		}
	}
}

func TestCroppedGIFKeepsTime(t *testing.T) {
	pal := color.Palette{color.Transparent, color.RGBA{255, 0, 0, 255}, color.RGBA{0, 255, 0, 255}, color.RGBA{0, 0, 255, 255}}
	g := &gif.GIF{LoopCount: 4, Delay: []int{7, 11, 23}, Disposal: []byte{gif.DisposalNone, gif.DisposalBackground, gif.DisposalNone},
		Config: image.Config{ColorModel: pal, Width: 60, Height: 40}}
	// The second frame lies outside the crop, the third one partly.
	for i, r := range []image.Rectangle{image.Rect(0, 0, 60, 40), image.Rect(0, 0, 10, 10), image.Rect(30, 20, 60, 40)} {
		f := image.NewPaletted(r, pal)
		for p := range f.Pix {
			f.Pix[p] = uint8(i + 1)
		}
		g.Image = append(g.Image, f)
	}
	var b bytes.Buffer
	if err := gif.EncodeAll(&b, g); err != nil {
		t.Fatal(err)
	}
	im, err := Sticker(bytes.NewReader(b.Bytes()), &Crop{20, 10, 30, 60, 40})
	if err != nil {
		t.Fatal(err)
	}
	out, err := gif.DecodeAll(bytes.NewReader(im.Full.Data))
	if err != nil || len(out.Image) != 3 || out.LoopCount != 4 || out.Config.Width != 30 || out.Config.Height != 30 {
		t.Fatalf("%v %+v", err, out.Config)
	}
	for i, d := range []int{7, 11, 23} {
		if out.Delay[i] != d {
			t.Errorf("frame %d lasts %d", i, out.Delay[i])
		}
	}
	if r := out.Image[2].Bounds(); r != image.Rect(10, 10, 30, 30) {
		t.Errorf("the third frame is at %v", r)
	}
	if !near(out.Image[0].At(5, 5), pal[1]) || !near(out.Image[1].At(0, 0), color.Transparent) || !near(out.Image[2].At(15, 15), pal[3]) {
		t.Error("wrong colours")
	}

	// A large animation can be used once the crop is small enough.
	big := &gif.GIF{}
	for range 2 {
		big.Image, big.Delay = append(big.Image, image.NewPaletted(image.Rect(0, 0, 600, 600), pal)), append(big.Delay, 5)
	}
	b.Reset()
	gif.EncodeAll(&b, big)
	if _, err := Sticker(bytes.NewReader(b.Bytes()), nil); !errors.Is(err, ErrPixels) {
		t.Error(err)
	}
	if _, err := Sticker(bytes.NewReader(b.Bytes()), &Crop{0, 0, 512, 600, 600}); err != nil {
		t.Error(err)
	}
}

// durations returns how long the frames of an animation in WebP take.
func durations(t *testing.T, data []byte) (loop int, ms []int) {
	t.Helper()
	all, ok := chunks(data[12:])
	if !ok {
		t.Fatal("broken file")
	}
	for _, c := range all {
		switch c.id {
		case "ANIM":
			loop = int(binary.LittleEndian.Uint16(c.data[4:]))
		case "ANMF":
			ms = append(ms, uint24(c.data[12:]))
		}
	}
	return
}

func TestAnimatedWebP(t *testing.T) {
	data, err := os.ReadFile("testdata/animated.webp") // 40×30, 3 frames, EXIF
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte("TAJNA-POLOHA")) {
		t.Fatal("the sample has no metadata")
	}
	im, err := Sticker(bytes.NewReader(data), nil)
	if err != nil {
		t.Fatal(err)
	}
	loop, ms := durations(t, im.Full.Data)
	if loop != 2 || len(ms) != 3 || ms[0] != 70 || ms[1] != 140 || ms[2] != 210 || im.Full.Mime != "image/webp" || im.Full.Width != 40 || im.Full.Height != 30 {
		t.Errorf("loop %d, frames %v, %s %d×%d", loop, ms, im.Full.Mime, im.Full.Width, im.Full.Height)
	}
	if bytes.Contains(im.Full.Data, []byte("TAJNA")) || bytes.Contains(im.Full.Data, []byte("EXIF")) {
		t.Error("metadata survived")
	}
	if again, err := Sticker(bytes.NewReader(im.Full.Data), nil); err != nil || !bytes.Equal(again.Full.Data, im.Full.Data) {
		t.Error("the result is not stable", err)
	}
	if _, err := Sticker(bytes.NewReader(data), &Crop{0, 0, 10, 40, 30}); !errors.Is(err, ErrCrop) {
		t.Error(err)
	}
	// Nothing broken gets through or crashes.
	for n := range len(data) {
		if _, err := sticker(data[:n], nil); err == nil {
			t.Fatalf("the first %d bytes were enough", n)
		}
	}
	for i := 12; i < len(data); i++ {
		bad := bytes.Clone(data)
		bad[i] ^= 0xff
		if im, err := sticker(bad, nil); err == nil && (im.Full.Width > maxStickerSide || im.Full.Height > maxStickerSide) {
			t.Fatalf("byte %d: %d×%d", i, im.Full.Width, im.Full.Height)
		}
	}
}
