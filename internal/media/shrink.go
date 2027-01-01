package media

import (
	"image"
	"math"

	"golang.org/x/image/draw"
)

// taps are the source pixels that make up one pixel of the result.
type taps struct {
	from    int
	weights []float32
}

// kernel prepares the Catmull-Rom filter for shrinking from n pixels to m.
func kernel(n, m int) []taps {
	scale := float64(n) / float64(m)
	out := make([]taps, m)
	for i := range out {
		mid := (float64(i)+0.5)*scale - 0.5
		from := max(0, int(math.Ceil(mid-2*scale)))
		to := min(n-1, int(math.Floor(mid+2*scale)))
		w, sum := make([]float32, to-from+1), 0.0
		for j := range w {
			t := math.Abs(float64(from+j)-mid) / scale
			v := 0.0
			if t < 1 {
				v = (1.5*t-2.5)*t*t + 1
			} else if t < 2 {
				v = ((-0.5*t+2.5)*t-4)*t + 2
			}
			w[j] = float32(v)
			sum += v
		}
		for j := range w {
			w[j] /= float32(sum)
		}
		out[i] = taps{from, w}
	}
	return out
}

// shrink scales an image down. draw.CatmullRom gives the same picture but keeps
// all rows of the source in between, 32 bytes per pixel, which is over 600 MB
// for a photo from a phone. Here only the rows under the filter are in memory.
func shrink(src image.Image, w, h int) *image.RGBA {
	b := src.Bounds()
	cols, rows := kernel(b.Dx(), w), kernel(b.Dy(), h)
	keep := 0
	for _, r := range rows {
		keep = max(keep, len(r.weights))
	}
	ring := make([][][4]float32, keep) // finished rows, row y is at y % keep
	for i := range ring {
		ring[i] = make([][4]float32, w)
	}
	const strip = 16 // rows converted to RGBA at once
	in := image.NewRGBA(image.Rect(0, 0, b.Dx(), strip))
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	sum, next := make([][4]float32, w), 0
	for y, r := range rows {
		for ; next < r.from+len(r.weights); next++ {
			if next%strip == 0 {
				draw.Draw(in, in.Bounds(), src, image.Pt(b.Min.X, b.Min.Y+next), draw.Src)
			}
			line, out := in.Pix[next%strip*in.Stride:], ring[next%keep]
			for x, c := range cols {
				var p [4]float32
				px := line[c.from*4:]
				for j, k := range c.weights {
					s := px[j*4 : j*4+4 : j*4+4]
					p[0] += k * float32(s[0])
					p[1] += k * float32(s[1])
					p[2] += k * float32(s[2])
					p[3] += k * float32(s[3])
				}
				out[x] = p
			}
		}
		clear(sum)
		for j, k := range r.weights {
			for x, p := range ring[(r.from+j)%keep] {
				sum[x][0] += k * p[0]
				sum[x][1] += k * p[1]
				sum[x][2] += k * p[2]
				sum[x][3] += k * p[3]
			}
		}
		out := dst.Pix[y*dst.Stride:]
		for x, p := range sum {
			// The filter overshoots; colour must not exceed the alpha either.
			a := min(max(p[3]+0.5, 0), 255)
			for i, v := range p[:3] {
				out[x*4+i] = uint8(min(max(v+0.5, 0), a))
			}
			out[x*4+3] = uint8(a)
		}
	}
	return dst
}
