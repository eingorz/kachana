package media

import (
	"bytes"
	"image"
	"image/color"
	"net/http"

	"golang.org/x/image/draw"
)

const brandSide = 1600

// picture decodes an upload for the look of the instance: PNG, WebP or JPEG,
// checked and re-encoded like any other image, without transparent margins.
// solid means it had no transparency at all.
func picture(data []byte) (img *image.NRGBA, solid bool, err error) {
	switch http.DetectContentType(data) {
	case "image/png", "image/webp", "image/jpeg":
	default:
		return nil, false, ErrType
	}
	im, err := process(data)
	if err != nil {
		return nil, false, err
	}
	src, _, err := image.Decode(bytes.NewReader(im.Full.Data))
	if err != nil {
		return nil, false, ErrBroken
	}
	b := src.Bounds()
	img = image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(img, img.Bounds(), src, b.Min, draw.Src)
	seen := image.Rectangle{}
	for y := range b.Dy() {
		row := img.Pix[y*img.Stride:]
		for x := range b.Dx() {
			if row[x*4+3] > 12 {
				seen = seen.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	if seen.Empty() {
		return nil, false, ErrEmpty
	}
	return img.SubImage(seen).(*image.NRGBA), img.Opaque(), nil
}

// Brand prepares a logo or a mascot. Of an outline only the transparency
// matters, so an opaque image is refused.
func Brand(src Source, outline bool) (File, error) {
	return inTurn(src, MaxBytes, func(data []byte) (File, error) { return brand(data, outline) })
}

func brand(data []byte, outline bool) (File, error) {
	img, solid, err := picture(data)
	if err != nil {
		return File{}, err
	}
	if outline && solid {
		return File{}, ErrOpaque
	}
	return encode(fit(img, brandSide), !outline)
}

var (
	iconDark  = color.NRGBA{0, 0, 0, 255}
	iconLight = color.NRGBA{0xfa, 0xfa, 0xf6, 255}
)

// Icons makes all sizes of the app icon from one image. A drawing with a
// transparent background gets a black or a light one, whichever it stands out
// on, and also a badge for the status bar of Android. A picture fills the icon.
func Icons(src Source) (map[string]File, error) { return inTurn(src, MaxBytes, icons) }

func icons(data []byte) (map[string]File, error) {
	img, _, err := picture(data)
	if err != nil {
		return nil, err
	}
	b, solid := img.Bounds(), img.Opaque()
	bg := iconDark
	if !solid {
		var sum, weight float64
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				c := img.NRGBAAt(x, y)
				a := float64(c.A)
				sum += a * (0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B))
				weight += a
			}
		}
		if sum/weight < 110 {
			bg = iconLight
		}
	}
	// place draws the image into a square, share of the side large.
	place := func(side int, share float64, back image.Image) *image.NRGBA {
		dst := image.NewNRGBA(image.Rect(0, 0, side, side))
		draw.Draw(dst, dst.Bounds(), back, image.Point{}, draw.Src)
		scale := share * float64(side) / float64(max(b.Dx(), b.Dy()))
		if solid {
			scale = float64(side) / float64(min(b.Dx(), b.Dy())) // cropped to the middle
		}
		w, h := max(1, int(float64(b.Dx())*scale+.5)), max(1, int(float64(b.Dy())*scale+.5))
		at := image.Pt((side-w)/2, (side-h)/2)
		draw.CatmullRom.Scale(dst, image.Rectangle{Min: at, Max: at.Add(image.Pt(w, h))}, img, b, draw.Over, nil)
		return dst
	}
	out := map[string]File{}
	add := func(name string, side int, share float64) (err error) {
		out[name], err = encodePNG(place(side, share, image.NewUniform(bg)))
		return err
	}
	for _, i := range []struct {
		name  string
		side  int
		share float64
	}{
		{"icon-48", 48, .88}, {"icon-192", 192, .8}, {"icon-512", 512, .8}, {"touch-180", 180, .72},
		// Launchers cut a maskable icon to any shape; only the circle over 80 %
		// of the side is safe, and this square fits into it.
		{"maskable-192", 192, .56}, {"maskable-512", 512, .56},
	} {
		if err := add(i.name, i.side, i.share); err != nil {
			return nil, err
		}
	}
	if !solid {
		// Android shows only the transparency.
		badge := place(96, .9, image.Transparent)
		for i := 0; i < len(badge.Pix); i += 4 {
			badge.Pix[i], badge.Pix[i+1], badge.Pix[i+2] = 255, 255, 255
		}
		if out["badge-96"], err = encodePNG(badge); err != nil {
			return nil, err
		}
	}
	return out, nil
}
