package media

import (
	"image"
	"unsafe"

	"golang.org/x/image/draw"
)

// orient applies an EXIF orientation (1-8). It moves the pixels inside the image
// it gets, because a second copy of a large photo would not fit into the memory
// for one image. The old image must not be used any more.
func orient(src image.Image, o int) image.Image {
	if o < 2 || o > 8 {
		return src
	}
	// Every orientation is a mirroring of the stored pixels, followed by an
	// exchange of both axes for the ones from 5 up.
	t := turning{o == 2 || o == 3 || o == 7 || o == 8, o == 3 || o == 4 || o == 6 || o == 7, o >= 5}
	r := src.Bounds()
	at := image.Rect(0, 0, r.Dx(), r.Dy())
	if t.swap {
		at = image.Rect(0, 0, r.Dy(), r.Dx())
	}
	switch m := src.(type) {
	case *image.YCbCr:
		if t.chroma(m) {
			return m
		}
	case *image.NYCbCrA:
		r := m.Rect
		if t.chroma(&m.YCbCr) {
			m.AStride = t.plane(m.A, m.AStride, r.Dx(), r.Dy(), 1)
			return m
		}
	case *image.RGBA:
		m.Stride, m.Rect = t.plane(m.Pix, m.Stride, r.Dx(), r.Dy(), 4), at
		return m
	case *image.NRGBA:
		m.Stride, m.Rect = t.plane(m.Pix, m.Stride, r.Dx(), r.Dy(), 4), at
		return m
	case *image.CMYK:
		m.Stride, m.Rect = t.plane(m.Pix, m.Stride, r.Dx(), r.Dy(), 4), at
		return m
	case *image.RGBA64:
		m.Stride, m.Rect = t.plane(m.Pix, m.Stride, r.Dx(), r.Dy(), 8), at
		return m
	case *image.NRGBA64:
		m.Stride, m.Rect = t.plane(m.Pix, m.Stride, r.Dx(), r.Dy(), 8), at
		return m
	case *image.Gray:
		m.Stride, m.Rect = t.plane(m.Pix, m.Stride, r.Dx(), r.Dy(), 1), at
		return m
	case *image.Gray16:
		m.Stride, m.Rect = t.plane(m.Pix, m.Stride, r.Dx(), r.Dy(), 2), at
		return m
	case *image.Paletted:
		m.Stride, m.Rect = t.plane(m.Pix, m.Stride, r.Dx(), r.Dy(), 1), at
		return m
	}
	// Rare kinds of JPEG, which store a colour for four pixels in a row.
	out := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	draw.Draw(out, out.Bounds(), src, r.Min, draw.Src)
	return orient(out, o)
}

type turning struct{ mirrorX, mirrorY, swap bool }

// rect is where a turned JPEG lies. It keeps one colour for two pixels,
// and the pair at an odd edge has just one. Its place at the other end is kept by
// an odd start of the image.
func (t turning) rect(r image.Rectangle) image.Rectangle {
	x, y, w, h := r.Min.X&1, r.Min.Y&1, r.Dx(), r.Dy()
	if t.mirrorX {
		x = r.Max.X & 1
	}
	if t.mirrorY {
		y = r.Max.Y & 1
	}
	if t.swap {
		x, y, w, h = y, x, h, w
	}
	return image.Rect(x, y, x+w, y+h)
}

// chroma turns all planes of a JPEG or WebP, unless the result has no name in
// the image package.
func (t turning) chroma(m *image.YCbCr) bool {
	r := m.Rect
	cw, ch := r.Dx(), r.Dy()
	halfX, halfY := (r.Max.X+1)/2-r.Min.X/2, (r.Max.Y+1)/2-r.Min.Y/2
	ratio := m.SubsampleRatio
	switch ratio {
	case image.YCbCrSubsampleRatio444:
	case image.YCbCrSubsampleRatio420:
		cw, ch = halfX, halfY
	case image.YCbCrSubsampleRatio422:
		if cw = halfX; t.swap {
			ratio = image.YCbCrSubsampleRatio440
		}
	case image.YCbCrSubsampleRatio440:
		if ch = halfY; t.swap {
			ratio = image.YCbCrSubsampleRatio422
		}
	default:
		return false
	}
	m.YStride = t.plane(m.Y, m.YStride, r.Dx(), r.Dy(), 1)
	t.plane(m.Cb, m.CStride, cw, ch, 1)
	m.CStride = t.plane(m.Cr, m.CStride, cw, ch, 1)
	m.Rect, m.SubsampleRatio = t.rect(r), ratio
	return true
}

// plane turns w×h pixels of size bytes and returns the new stride.
func (t turning) plane(pix []byte, stride, w, h, size int) int {
	for y := 1; y < h; y++ { // close the gaps between rows
		copy(pix[y*w*size:(y+1)*w*size], pix[y*stride:])
	}
	pix = pix[:w*h*size]
	switch size {
	case 1:
		turnPixels(pix, t, w, h)
	case 2:
		turnPixels(pixels[[2]byte](pix, size), t, w, h)
	case 4:
		turnPixels(pixels[[4]byte](pix, size), t, w, h)
	case 8:
		turnPixels(pixels[[8]byte](pix, size), t, w, h)
	}
	if t.swap {
		w = h
	}
	return w * size
}

// pixels looks at bytes as at arrays of them, which need no alignment.
func pixels[T any](b []byte, size int) []T {
	return unsafe.Slice((*T)(unsafe.Pointer(unsafe.SliceData(b))), len(b)/size)
}

func turnPixels[T any](p []T, t turning, w, h int) {
	if t.mirrorX {
		for y := range h {
			row := p[y*w : (y+1)*w]
			for a, b := 0, w-1; a < b; a, b = a+1, b-1 {
				row[a], row[b] = row[b], row[a]
			}
		}
	}
	if t.mirrorY {
		for a, b := 0, h-1; a < b; a, b = a+1, b-1 {
			one, two := p[a*w:(a+1)*w], p[b*w:(b+1)*w]
			for x := range one {
				one[x], two[x] = two[x], one[x]
			}
		}
	}
	if !t.swap || w == 1 || h == 1 {
		return
	}
	// The pixel at i belongs to i%w*h + i/w, where another one is in its way, and
	// so on around a circle. One bit for each pixel says which are done.
	done := make([]uint64, len(p)/64+1)
	for start := 1; start < len(p)-1; start++ {
		if done[start/64]&(1<<(start%64)) != 0 {
			continue
		}
		v, i := p[start], start
		for {
			i = i%w*h + i/w
			v, p[i] = p[i], v
			done[i/64] |= 1 << (i % 64)
			if i == start {
				break
			}
		}
	}
}
