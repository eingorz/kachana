// Package media turns an untrusted upload into clean image files. The type is
// decided by content, and pixels are always re-encoded, which drops EXIF, GPS
// and anything else hidden in the original file.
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
	"net/http"

	"golang.org/x/image/draw"
	"golang.org/x/image/webp"
)

const (
	MaxBytes  = 20 << 20
	maxPixels = 50_000_000
	maxSide   = 20_000
	fullSide  = 2560
	thumbSide = 480
	// Animated GIFs keep every frame in memory while re-encoding.
	maxGIFFrames = 1000
	maxGIFPixels = 150_000_000
	// Opaque PNGs above this size become JPEG.
	maxPNGBytes = 2 << 20
	// Reactions
	maxStickerBytes = 1 << 20
	maxStickerSide  = 512
	stickerSide     = 128
)

var (
	ErrType     = errors.New("unsupported image type")
	ErrBytes    = errors.New("image file too large")
	ErrPixels   = errors.New("image dimensions too large")
	ErrBroken   = errors.New("image cannot be decoded")
	ErrAnimated = errors.New("animated webp is not supported")
	ErrOpaque   = errors.New("an outline needs a transparent background")
	ErrEmpty    = errors.New("nothing is visible in the image")
)

type File struct {
	Data          []byte
	Mime          string
	Width, Height int
}

type Image struct{ Full, Thumb File }

// Process validates and re-encodes an upload.
func Process(src Source) (*Image, error) { return inTurn(src, MaxBytes, process) }

// decoded is an upload that passed all limits.
type decoded struct {
	kind string
	img  image.Image // the first frame of an animation
	turn int         // EXIF orientation, not applied yet
	anim *gif.GIF    // nil for a still image
}

func decode(data []byte) (*decoded, error) {
	kind := http.DetectContentType(data)
	var cfg image.Config
	var err error
	switch kind {
	case "image/jpeg":
		cfg, err = jpeg.DecodeConfig(bytes.NewReader(data))
	case "image/png":
		cfg, err = png.DecodeConfig(bytes.NewReader(data))
	case "image/gif":
		cfg, err = gif.DecodeConfig(bytes.NewReader(data))
	case "image/webp":
		if webpAnimated(data) {
			return nil, ErrAnimated
		}
		cfg, err = webp.DecodeConfig(bytes.NewReader(data))
	default:
		return nil, ErrType
	}
	if err != nil || cfg.Width < 1 || cfg.Height < 1 {
		return nil, ErrBroken
	}
	if cfg.Width > maxSide || cfg.Height > maxSide || cfg.Width*cfg.Height > maxPixels ||
		decodedBytes(kind, data, cfg) > maxDecoded {
		return nil, ErrPixels
	}

	d := &decoded{kind: kind, turn: orientation(kind, data)}
	switch kind {
	case "image/jpeg":
		d.img, err = jpeg.Decode(bytes.NewReader(data))
	case "image/png":
		d.img, err = png.Decode(bytes.NewReader(data))
	case "image/webp":
		d.img, err = webp.Decode(bytes.NewReader(data))
	case "image/gif":
		frames, pixels, ok := gifSize(data)
		if !ok {
			return nil, ErrBroken
		}
		if frames > maxGIFFrames || pixels > maxGIFPixels || frames > 1 && pixels+4*cfg.Width*cfg.Height > maxDecoded {
			return nil, ErrPixels
		}
		var g *gif.GIF
		if g, err = gif.DecodeAll(bytes.NewReader(data)); err != nil || len(g.Image) == 0 {
			return nil, ErrBroken
		}
		if frames > 1 {
			d.anim = g
		}
		// A frame can be smaller than the canvas, and that is what people see.
		if d.img = g.Image[0]; frames > 1 || d.img.Bounds() != image.Rect(0, 0, cfg.Width, cfg.Height) {
			d.img = firstFrame(g)
		}
	}
	if err != nil || d.img == nil {
		return nil, ErrBroken
	}
	return d, nil
}

func process(data []byte) (*Image, error) {
	d, err := decode(data)
	if err != nil {
		return nil, err
	}
	if d.anim != nil {
		return encodeAnimation(d.anim)
	}
	// Shrink first: rotating the smaller image is cheaper.
	img := orient(fit(d.img, fullSide), d.turn)
	full, err := encode(img, d.kind == "image/jpeg")
	if err != nil {
		return nil, err
	}
	thumb, err := encode(fit(img, thumbSide), true)
	if err != nil {
		return nil, err
	}
	return &Image{Full: full, Thumb: thumb}, nil
}

// Square makes an avatar from the chosen square, or from the middle of the
// image when crop is nil.
func Square(src Source, side int, crop *Crop) (*Image, error) {
	return inTurn(src, MaxBytes, func(data []byte) (*Image, error) { return square(data, side, crop) })
}

func square(data []byte, side int, crop *Crop) (*Image, error) {
	d, err := decode(data)
	if err != nil {
		return nil, err
	}
	if crop == nil {
		w, h := d.img.Bounds().Dx(), d.img.Bounds().Dy()
		if d.turn >= 5 {
			w, h = h, w
		}
		c := centre(w, h)
		crop = &c
	}
	cut, err := crop.cut(d.img, d.turn)
	if err != nil {
		return nil, err
	}
	in := orient(fit(cut, side), d.turn)
	dst := image.NewRGBA(image.Rect(0, 0, side, side))
	draw.CatmullRom.Scale(dst, dst.Bounds(), in, in.Bounds(), draw.Src, nil)
	f, err := encode(dst, true)
	if err != nil {
		return nil, err
	}
	return &Image{Full: f, Thumb: f}, nil
}

// Sticker prepares the image of a reaction: small, with transparency, whole
// when crop is nil. An animation keeps its size, so a large one is refused.
func Sticker(src Source, crop *Crop) (*Image, error) {
	return inTurn(src, maxStickerBytes, func(data []byte) (*Image, error) { return sticker(data, crop) })
}

// PackedSticker is Sticker for an image from a package. One that was stored here
// before can be a little larger than the file it was made from.
func PackedSticker(src Source) (*Image, error) {
	return inTurn(src, 2*maxStickerBytes, func(data []byte) (*Image, error) { return sticker(data, nil) })
}

func sticker(data []byte, crop *Crop) (*Image, error) {
	switch kind := http.DetectContentType(data); {
	case kind == "image/jpeg":
		return nil, ErrType
	case kind == "image/webp" && webpAnimated(data):
		if crop != nil {
			return nil, ErrCrop // the page does not offer it
		}
		return processWebP(data)
	}
	d, err := decode(data)
	if err != nil {
		return nil, err
	}
	if g := d.anim; g != nil {
		if crop != nil {
			if err := crop.cutAnimation(g); err != nil {
				return nil, err
			}
		}
		if g.Config.Width > maxStickerSide || g.Config.Height > maxStickerSide {
			return nil, ErrPixels
		}
		return encodeAnimation(g)
	}
	if crop != nil {
		if d.img, err = crop.cut(d.img, d.turn); err != nil {
			return nil, err
		}
	}
	f, err := encode(orient(fit(d.img, stickerSide), d.turn), false)
	if err != nil {
		return nil, err
	}
	return &Image{Full: f, Thumb: f}, nil
}

func fit(src image.Image, side int) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= side && h <= side {
		return src
	}
	if w >= h {
		w, h = side, max(1, h*side/w)
	} else {
		w, h = max(1, w*side/h), side
	}
	return shrink(src, w, h)
}

func opaque(img image.Image) bool {
	o, ok := img.(interface{ Opaque() bool })
	return ok && o.Opaque()
}

func encode(img image.Image, preferJPEG bool) (File, error) {
	var buf bytes.Buffer
	b := img.Bounds()
	solid := opaque(img)
	if !(preferJPEG && solid) {
		if err := png.Encode(&buf, img); err != nil {
			return File{}, err
		}
		if !solid || buf.Len() <= maxPNGBytes {
			return File{buf.Bytes(), "image/png", b.Dx(), b.Dy()}, nil
		}
		buf.Reset()
	}
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 86}); err != nil {
		return File{}, err
	}
	return File{buf.Bytes(), "image/jpeg", b.Dx(), b.Dy()}, nil
}

func encodePNG(img image.Image) (File, error) {
	var buf bytes.Buffer
	err := png.Encode(&buf, img)
	b := img.Bounds()
	return File{buf.Bytes(), "image/png", b.Dx(), b.Dy()}, err
}

// orient applies an EXIF orientation (1-8) to the pixels.
func orient(src image.Image, o int) image.Image {
	if o < 2 || o > 8 {
		return src
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	in := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(in, in.Bounds(), src, b.Min, draw.Src)
	dw, dh := w, h
	if o >= 5 {
		dw, dh = h, w
	}
	out := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := range h {
		for x := range w {
			var dx, dy int
			switch o {
			case 2:
				dx, dy = w-1-x, y
			case 3:
				dx, dy = w-1-x, h-1-y
			case 4:
				dx, dy = x, h-1-y
			case 5:
				dx, dy = y, x
			case 6:
				dx, dy = h-1-y, x
			case 7:
				dx, dy = h-1-y, w-1-x
			case 8:
				dx, dy = y, w-1-x
			}
			out.SetRGBA(dx, dy, color.RGBA(in.RGBAAt(x, y)))
		}
	}
	return out
}

// orientation finds the EXIF orientation tag; 1 when there is none.
func orientation(kind string, data []byte) int {
	switch kind {
	case "image/jpeg":
		for p := 2; p+4 <= len(data) && data[p] == 0xFF; {
			marker, n := data[p+1], int(binary.BigEndian.Uint16(data[p+2:]))
			if marker == 0xDA || n < 2 || p+2+n > len(data) {
				break
			}
			seg := data[p+4 : p+2+n]
			if marker == 0xE1 && bytes.HasPrefix(seg, []byte("Exif\x00\x00")) {
				return tiffOrientation(seg[6:])
			}
			p += 2 + n
		}
	case "image/png":
		for p := 8; p+12 <= len(data); {
			n := int(binary.BigEndian.Uint32(data[p:]))
			if n < 0 || p+12+n > len(data) {
				break
			}
			if string(data[p+4:p+8]) == "eXIf" {
				return tiffOrientation(data[p+8 : p+8+n])
			}
			p += 12 + n
		}
	case "image/webp":
		for p := 12; p+8 <= len(data); {
			n := int(binary.LittleEndian.Uint32(data[p+4:]))
			if n < 0 || p+8+n > len(data) {
				break
			}
			if string(data[p:p+4]) == "EXIF" {
				return tiffOrientation(bytes.TrimPrefix(data[p+8:p+8+n], []byte("Exif\x00\x00")))
			}
			p += 8 + n + n&1
		}
	}
	return 1
}

func tiffOrientation(t []byte) int {
	if len(t) < 8 {
		return 1
	}
	var bo binary.ByteOrder = binary.BigEndian
	if t[0] == 'I' {
		bo = binary.LittleEndian
	}
	at := uint64(bo.Uint32(t[4:]))
	if at+2 > uint64(len(t)) {
		return 1
	}
	n := uint64(bo.Uint16(t[at:]))
	for i := range n {
		e := at + 2 + i*12
		if e+12 > uint64(len(t)) {
			break
		}
		if bo.Uint16(t[e:]) == 0x0112 {
			if v := int(bo.Uint16(t[e+8:])); v >= 1 && v <= 8 {
				return v
			}
			break
		}
	}
	return 1
}

// gifSize walks the block structure without decompressing anything, so an
// animation that would explode in memory is refused before decoding.
func gifSize(d []byte) (frames, pixels int, ok bool) {
	if len(d) < 13 {
		return 0, 0, false
	}
	canvas := int(binary.LittleEndian.Uint16(d[6:])) * int(binary.LittleEndian.Uint16(d[8:]))
	p := 13
	if d[10]&0x80 != 0 {
		p += 3 << (d[10]&7 + 1)
	}
	skip := func() bool {
		for p < len(d) {
			n := int(d[p])
			p += n + 1
			if n == 0 {
				return true
			}
		}
		return false
	}
	for p < len(d) {
		switch d[p] {
		case 0x21:
			p += 2
			if !skip() {
				return 0, 0, false
			}
		case 0x2C:
			if p+10 > len(d) {
				return 0, 0, false
			}
			frames++
			pixels += int(binary.LittleEndian.Uint16(d[p+5:])) * int(binary.LittleEndian.Uint16(d[p+7:]))
			flags := d[p+9]
			p += 10
			if flags&0x80 != 0 {
				p += 3 << (flags&7 + 1)
			}
			p++ // LZW minimum code size
			if !skip() {
				return 0, 0, false
			}
		default: // 0x3B trailer, or junk that the decoder will judge
			return frames, max(pixels, canvas), frames > 0
		}
	}
	return frames, max(pixels, canvas), frames > 0
}
