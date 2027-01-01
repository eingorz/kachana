package media

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"strconv"
	"strings"

	"golang.org/x/image/draw"
)

// ErrCrop means a crop that does not fit the image it came with.
var ErrCrop = errors.New("the crop does not fit the image")

// Crop is a square chosen in a browser: its corner and side in pixels of the
// image as people see it, already turned, and the size of that image.
type Crop struct{ X, Y, Side, Width, Height int }

// ParseCrop reads "x,y,side,width,height". An empty text is no crop.
func ParseCrop(s string) (*Crop, error) {
	if s == "" {
		return nil, nil
	}
	parts := strings.Split(s, ",")
	if len(parts) != 5 {
		return nil, ErrCrop
	}
	var n [5]int
	for i, p := range parts {
		v, err := strconv.Atoi(p)
		if err != nil || v < 0 || v > maxSide {
			return nil, ErrCrop
		}
		n[i] = v
	}
	c := Crop{n[0], n[1], n[2], n[3], n[4]}
	if c.Side < 1 || c.X+c.Side > c.Width || c.Y+c.Side > c.Height {
		return nil, ErrCrop
	}
	return &c, nil
}

func centre(w, h int) Crop {
	n := min(w, h)
	return Crop{(w - n) / 2, (h - n) / 2, n, w, h}
}

// cut takes the square out of the decoded pixels, before they are turned.
func (c Crop) cut(img image.Image, turn int) (image.Image, error) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if turn >= 5 {
		w, h = h, w
	}
	if c.Width != w || c.Height != h {
		return nil, ErrCrop
	}
	// How far the square is from the other edges. Each orientation says which
	// edges of the stored pixels are the left and the top one.
	right, bottom := w-c.X-c.Side, h-c.Y-c.Side
	at := map[int]image.Point{
		2: {X: right, Y: c.Y}, 3: {X: right, Y: bottom}, 4: {X: c.X, Y: bottom},
		5: {X: c.Y, Y: c.X}, 6: {X: c.Y, Y: right}, 7: {X: bottom, Y: right}, 8: {X: bottom, Y: c.X},
	}
	p, ok := at[turn]
	if !ok {
		p = image.Pt(c.X, c.Y)
	}
	p = p.Add(b.Min)
	sub, ok := img.(interface {
		SubImage(image.Rectangle) image.Image
	})
	if !ok {
		return nil, ErrBroken
	}
	return sub.SubImage(image.Rectangle{Min: p, Max: p.Add(image.Pt(c.Side, c.Side))}), nil
}

// cutAnimation crops every frame. Their timing and number stay.
func (c Crop) cutAnimation(g *gif.GIF) error {
	if c.Width != g.Config.Width || c.Height != g.Config.Height {
		return ErrCrop
	}
	r := image.Rect(c.X, c.Y, c.X+c.Side, c.Y+c.Side)
	for i, f := range g.Image {
		if f.Bounds().Intersect(r).Empty() {
			// Nothing changes inside, but the time still has to pass.
			g.Image[i] = image.NewPaletted(image.Rect(0, 0, 1, 1), color.Palette{color.Transparent})
			if i < len(g.Disposal) {
				g.Disposal[i] = gif.DisposalNone
			}
			continue
		}
		in := f.SubImage(r).(*image.Paletted)
		in.Rect = in.Rect.Sub(r.Min)
		g.Image[i] = in
	}
	g.Config.Width, g.Config.Height = c.Side, c.Side
	return nil
}

// firstFrame is what an animation starts with, on the whole canvas.
func firstFrame(g *gif.GIF) image.Image {
	canvas := image.NewRGBA(image.Rect(0, 0, g.Config.Width, g.Config.Height))
	f := g.Image[0]
	draw.Draw(canvas, f.Bounds(), f, f.Bounds().Min, draw.Over)
	return canvas
}

func encodeAnimation(g *gif.GIF) (*Image, error) {
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		return nil, ErrBroken
	}
	thumb, err := encode(fit(firstFrame(g), thumbSide), true)
	if err != nil {
		return nil, err
	}
	return &Image{Full: File{buf.Bytes(), "image/gif", g.Config.Width, g.Config.Height}, Thumb: thumb}, nil
}
