package media

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"runtime"
	"testing"
	"time"

	"golang.org/x/image/draw"
)

// pngOf makes a PNG of any kind whose pixels are all the same. Of a large one
// only the beginning is there.
func pngOf(w, h int, depth, colour, interlace byte, pixel int) []byte {
	var idat bytes.Buffer
	z := zlib.NewWriter(&idat)
	row := make([]byte, 1+w*pixel)
	for range min(h, 1000) {
		z.Write(row)
	}
	z.Close()
	out := []byte("\x89PNG\r\n\x1a\n")
	chunk := func(kind string, b []byte) {
		out = binary.BigEndian.AppendUint32(out, uint32(len(b)))
		body := append([]byte(kind), b...)
		out = binary.BigEndian.AppendUint32(append(out, body...), crc32.ChecksumIEEE(body))
	}
	head := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, uint32(w)), uint32(h))
	chunk("IHDR", append(head, depth, colour, 0, 0, interlace))
	chunk("IDAT", idat.Bytes())
	chunk("IEND", nil)
	return out
}

func allocated(fn func()) int64 {
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	fn()
	runtime.ReadMemStats(&b)
	return int64(b.TotalAlloc - a.TotalAlloc)
}

// Everything that is ever allocated for a photo from a phone has to fit, even
// if the garbage collector never ran. This one was shot on its side, which
// takes the most work.
func TestPhonePhotoFitsIntoMemory(t *testing.T) {
	var photo bytes.Buffer
	jpeg.Encode(&photo, image.NewYCbCr(image.Rect(0, 0, 8064, 6048), image.YCbCrSubsampleRatio420), nil)
	data := withEXIF(photo.Bytes(), 6)
	var im *Image
	var err error
	n := allocated(func() { im, err = Process(bytes.NewReader(data)) })
	if err != nil || im.Full.Width != 6048 || im.Full.Height != 8064 {
		t.Fatalf("%v", err)
	}
	if n > 250e6 {
		t.Errorf("%d MB for a 48 Mpx photo", n/1e6)
	}
}

func TestLargeDecodedImagesAreRefused(t *testing.T) {
	// 50 Mpx in 16 bits: a few hundred kB that need 400 MB.
	for name, data := range map[string][]byte{
		"16 bits":           pngOf(7071, 7071, 16, 6, 0, 8),
		"16 bits interlace": pngOf(5000, 5000, 16, 6, 1, 8),
	} {
		var err error
		if n := allocated(func() { _, err = Process(bytes.NewReader(data)) }); !errors.Is(err, ErrPixels) || n > 50e6 {
			t.Errorf("%s: %v after %d MB", name, err, n/1e6)
		}
	}
	// The same number of pixels in 8 bits is fine, and so are 16 bits of fewer.
	if n := decodedBytes("image/png", pngOf(7071, 7071, 8, 2, 0, 3), image.Config{Width: 7071, Height: 7071}); n > maxDecoded {
		t.Errorf("%d MB for 8 bits", n/1e6)
	}
	if _, err := Process(bytes.NewReader(pngOf(1000, 1000, 16, 6, 0, 8))); err != nil {
		t.Error(err)
	}
}

func TestJPEGSamples(t *testing.T) {
	sof := func(marker byte, comps ...byte) []byte {
		b := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0, 4, 1, 2, 7, 0xFF, 0, 0xFF, 0xFF, marker, 0, byte(8 + 3*len(comps)), 8, 0, 9, 0, 9, byte(len(comps))}
		for i, c := range comps {
			b = append(b, byte(i), c, 0)
		}
		return b
	}
	for _, c := range []struct {
		data        []byte
		tenths      int64
		progressive bool
	}{
		{sof(0xC0, 0x11), 10, false}, {sof(0xC0, 0x22, 0x11, 0x11), 15, false}, {sof(0xC2, 0x22, 0x11, 0x11), 15, true},
		{sof(0xC1, 0x21, 0x11, 0x11), 20, false}, {sof(0xC0, 0x11, 0x11, 0x11), 30, false}, {sof(0xC0, 0x31, 0x11, 0x11), 30, false},
		{sof(0xC0, 0x22, 0x21, 0x11), 30, false}, {sof(0xC2, 0x11, 0x11, 0x11, 0x11), 40, true}, {sof(0xC2, 0x11)[:20], 40, true}, {nil, 40, true},
	} {
		if n, p := jpegSamples(c.data); n != c.tenths || p != c.progressive {
			t.Errorf("% x: %d %v", c.data, n, p)
		}
	}
}

// watched tells when its content is read.
type watched struct {
	*bytes.Reader
	read chan struct{}
}

func (w watched) ReadAt(p []byte, off int64) (int, error) {
	select {
	case w.read <- struct{}{}:
	default:
	}
	return w.Reader.ReadAt(p, off)
}

// A waiting upload is not in memory yet.
func TestOneImageAtATime(t *testing.T) {
	turn <- struct{}{} // somebody else is being processed
	src := watched{bytes.NewReader(pngOf(9, 9, 8, 2, 0, 3)), make(chan struct{}, 1)}
	done := make(chan error)
	go func() { _, err := Process(src); done <- err }()
	select {
	case <-src.read:
		t.Error("read before its turn")
	case <-done:
		t.Error("processed next to another image")
	case <-time.After(50 * time.Millisecond):
	}
	<-turn
	if err := <-done; err != nil {
		t.Error(err)
	}
	if _, err := Process(io.NewSectionReader(src, 0, MaxBytes+1)); !errors.Is(err, ErrBytes) {
		t.Error(err)
	}
}

// The result must look like that of the library it replaces.
func TestShrink(t *testing.T) {
	src := image.NewNRGBA(image.Rect(3, 5, 403, 305))
	for y := range 300 {
		for x := range 400 {
			src.SetNRGBA(x+3, y+5, color.NRGBA{uint8(x * 5), uint8(y * 3), uint8(x * y / 50), uint8(128 + (x/40+y/30)%2*127)})
		}
	}
	for _, size := range []image.Point{{97, 73}, {399, 299}, {1, 1}, {13, 300}} {
		want := image.NewRGBA(image.Rectangle{Max: size})
		draw.CatmullRom.Scale(want, want.Bounds(), src, src.Bounds(), draw.Src, nil)
		got := shrink(src, size.X, size.Y)
		for i := range got.Pix {
			if d := int(got.Pix[i]) - int(want.Pix[i]); d < -3 || d > 3 {
				t.Fatalf("%v: byte %d is %d, want %d", size, i, got.Pix[i], want.Pix[i])
			}
		}
	}
	white := image.NewUniform(color.White)
	flat := image.NewYCbCr(image.Rect(0, 0, 50, 50), image.YCbCrSubsampleRatio420)
	for i := range flat.Y {
		flat.Y[i] = 255
	}
	for i := range flat.Cb {
		flat.Cb[i], flat.Cr[i] = 128, 128
	}
	if s := shrink(flat, 7, 7); !s.Opaque() || s.At(3, 3) != white.RGBA64At(0, 0) && s.RGBAAt(3, 3) != (color.RGBA{255, 255, 255, 255}) {
		t.Errorf("white became %v", s.At(3, 3))
	}
}
