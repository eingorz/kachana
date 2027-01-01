package demo

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"

	"golang.org/x/image/vector"

	"github.com/eingorz/kachana/internal/media"
)

// The pictures are drawn in code, so the binary carries nobody's photos.

type canvas struct{ *image.RGBA }

func newCanvas(w, h int, bg uint32) canvas {
	c := canvas{image.NewRGBA(image.Rect(0, 0, w, h))}
	c.poly(bg, 0, 0, float64(w), 0, float64(w), float64(h), 0, float64(h))
	return c
}

func rgb(v uint32) color.RGBA { return color.RGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 255} }

func (c canvas) poly(col uint32, xy ...float64) {
	// Only the part of the canvas around the shape is looked at.
	x0, y0, x1, y1 := xy[0], xy[1], xy[0], xy[1]
	for i := 2; i < len(xy); i += 2 {
		x0, y0, x1, y1 = min(x0, xy[i]), min(y0, xy[i+1]), max(x1, xy[i]), max(y1, xy[i+1])
	}
	b := image.Rect(int(math.Floor(x0)), int(math.Floor(y0)), int(math.Ceil(x1))+1, int(math.Ceil(y1))+1).Intersect(c.Bounds())
	if b.Empty() {
		return
	}
	at := func(i int) (x, y float32) {
		return float32(xy[i] - float64(b.Min.X)), float32(xy[i+1] - float64(b.Min.Y))
	}
	r := vector.NewRasterizer(b.Dx(), b.Dy())
	r.MoveTo(at(0))
	for i := 2; i < len(xy); i += 2 {
		r.LineTo(at(i))
	}
	r.ClosePath()
	r.Draw(c.RGBA, b, image.NewUniform(rgb(col)), image.Point{})
}

func (c canvas) oval(col uint32, x, y, rx, ry, turn float64) {
	var p []float64
	s, k := math.Sincos(turn)
	for i := range 64 {
		b, a := math.Sincos(float64(i) / 64 * 2 * math.Pi)
		a, b = a*rx, b*ry
		p = append(p, x+a*k-b*s, y+a*s+b*k)
	}
	c.poly(col, p...)
}

func (c canvas) line(col uint32, w float64, xy ...float64) {
	for i := 0; i+3 < len(xy); i += 2 {
		x1, y1, x2, y2 := xy[i], xy[i+1], xy[i+2], xy[i+3]
		n := math.Hypot(x2-x1, y2-y1)
		dx, dy := (y2-y1)/n*w/2, (x1-x2)/n*w/2
		c.poly(col, x1+dx, y1+dy, x2+dx, y2+dy, x2-dx, y2-dy, x1-dx, y1-dy)
		c.oval(col, x1, y1, w/2, w/2, 0)
		c.oval(col, x2, y2, w/2, w/2, 0)
	}
}

func (c canvas) process() (*media.Image, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, c); err != nil {
		return nil, err
	}
	return media.Process(bytes.NewReader(buf.Bytes()))
}

func picture(name string) (*media.Image, error) {
	var c canvas
	switch name {
	case "schnitzel": // an empty plate with crumbs
		c = newCanvas(1000, 750, 0x7a8f6a)
		c.oval(0xd8d5cc, 500, 385, 360, 300, 0)
		c.oval(0xf6f4ee, 500, 375, 350, 290, 0)
		c.oval(0xe9e6dd, 500, 375, 240, 195, 0)
		for i := range 26 {
			a := float64(i) * 2.4
			d := 12 * math.Sqrt(float64(i)) * 3
			c.oval(0xb9772e, 520+math.Cos(a)*d, 380+math.Sin(a)*d*.8, 5+float64(i%4)*2, 4+float64(i%3)*2, a)
		}
		c.poly(0xf3dc4a, 330, 300, 420, 330, 350, 390)
		c.line(0x9aa0a4, 16, 890, 180, 890, 600)
		c.line(0x9aa0a4, 6, 875, 180, 875, 270)
		c.line(0x9aa0a4, 6, 905, 180, 905, 270)
	case "duck": // drawn in Paint, legs in the wrong place
		c = newCanvas(900, 800, 0xffffff)
		c.oval(0xffd83a, 430, 470, 230, 150, .1)
		c.oval(0xffd83a, 640, 250, 105, 100, 0)
		c.poly(0xffd83a, 560, 280, 690, 330, 600, 460, 500, 400)
		c.poly(0xff8a1f, 730, 220, 870, 250, 860, 275, 735, 290)
		c.oval(0x111111, 660, 225, 16, 20, 0)
		c.oval(0x111111, 600, 232, 9, 9, 0)
		c.line(0xff8a1f, 16, 230, 520, 190, 720, 130, 735)
		c.line(0xff8a1f, 16, 270, 560, 255, 720, 320, 742)
		c.line(0x111111, 6, 350, 440, 420, 520, 520, 500, 560, 430)
		c.line(0x2f9fe0, 10, 40, 760, 140, 778, 260, 758, 400, 780, 560, 756, 720, 779, 860, 760)
	case "drill":
		c = newCanvas(1000, 700, 0xb98d5b)
		for y := 60.0; y < 700; y += 130 {
			c.line(0x9d7445, 4, 0, y, 1000, y+12)
		}
		c.poly(0x1f5fbf, 280, 180, 660, 180, 700, 240, 660, 330, 280, 330)
		c.poly(0x174a96, 330, 320, 470, 320, 430, 560, 290, 560)
		c.poly(0x222222, 260, 545, 470, 545, 470, 620, 260, 620)
		c.poly(0x2b2b2b, 690, 215, 770, 232, 770, 280, 690, 300)
		c.line(0xa9adb0, 14, 770, 256, 930, 256)
		c.poly(0xc23b3b, 470, 335, 510, 335, 490, 390, 460, 390)
	case "game":
		c = newCanvas(1200, 750, 0x1f6b43)
		for i, col := range []uint32{0xc92a2a, 0x1a1a1a, 0xc92a2a, 0x1a1a1a, 0xc92a2a} {
			a := -.5 + float64(i)*.25
			x, y := 330+float64(i)*130, 400+math.Abs(a)*110
			s, k := math.Sincos(a)
			at := func(dx, dy float64) (float64, float64) { return x + dx*k - dy*s, y + dx*s + dy*k }
			x1, y1 := at(-80, -120)
			x2, y2 := at(80, -120)
			x3, y3 := at(80, 120)
			x4, y4 := at(-80, 120)
			c.poly(0xcfcfc6, x1-4, y1+4, x2-4, y2+4, x3-4, y3+6, x4-4, y4+6)
			c.poly(0xfbfaf5, x1, y1, x2, y2, x3, y3, x4, y4)
			px, py := at(0, -36)
			qx, qy := at(30, 0)
			rx, ry := at(0, 36)
			tx, ty := at(-30, 0)
			c.poly(col, px, py, qx, qy, rx, ry, tx, ty)
		}
	case "clock":
		c = newCanvas(900, 900, 0x24303c)
		c.oval(0x10161c, 450, 458, 352, 352, 0)
		c.oval(0xf4f1e6, 450, 450, 340, 340, 0)
		for i := range 12 {
			s, k := math.Sincos(float64(i) / 6 * math.Pi)
			c.line(0x1a1a1a, 14, 450+s*300, 450-k*300, 450+s*260, 450-k*260)
		}
		c.line(0x1a1a1a, 26, 450, 450, 345, 632)
		c.line(0x1a1a1a, 16, 450, 450, 450, 190)
		c.oval(0xc0392b, 450, 450, 24, 24, 0)
	case "milk": // the one that stayed in the shop
		c = newCanvas(800, 1000, 0xb7d3c6)
		c.poly(0x8fb3a4, 0, 820, 800, 820, 800, 1000, 0, 1000)
		c.poly(0xf7f7f2, 250, 360, 550, 360, 550, 860, 250, 860)
		c.poly(0xdcdcd2, 250, 360, 550, 360, 480, 210, 320, 210)
		c.poly(0xf7f7f2, 320, 150, 480, 150, 480, 212, 320, 212)
		c.poly(0x2f6fb5, 250, 520, 550, 520, 550, 680, 250, 680)
		c.oval(0xf7f7f2, 400, 600, 50, 58, 0)
	case "kettle":
		c = newCanvas(1000, 800, 0xe2d3bd)
		c.poly(0xc4ae8f, 0, 660, 1000, 660, 1000, 800, 0, 800)
		c.line(0x2b2b2b, 34, 640, 250, 760, 280, 750, 520, 660, 560)
		c.poly(0xb9c0c4, 340, 220, 640, 220, 700, 660, 290, 660)
		c.poly(0xb9c0c4, 350, 260, 250, 230, 320, 380)
		c.oval(0x2b2b2b, 490, 215, 150, 26, 0)
		c.oval(0x2b2b2b, 490, 180, 26, 22, 0)
		for i := range 16 {
			a := float64(i) * 2.4
			c.oval(0xfaf7ee, 490+math.Cos(a)*float64(i)*13, 715+math.Sin(a)*26, 17, 8, a)
		}
	case "cat": // asleep on the laundry
		c = newCanvas(1100, 850, 0x39424f)
		c.poly(0x2b323c, 0, 600, 1100, 600, 1100, 850, 0, 850)
		c.oval(0xdfe6ea, 400, 660, 360, 130, .06)
		c.oval(0xc4d3dc, 760, 680, 290, 110, -.08)
		c.oval(0xf1f4f5, 560, 620, 330, 95, 0)
		c.oval(0xc8722f, 590, 500, 270, 165, .05)
		c.oval(0xdb8a3f, 560, 520, 190, 110, .1)
		for i := range 4 {
			x := 590 + float64(i)*62
			c.line(0x9c511d, 17, x, 360+float64(i*i)*7, x+26, 440+float64(i*i)*7)
		}
		c.line(0xc8722f, 52, 830, 560, 800, 640, 660, 655, 560, 630)
		c.poly(0xc8722f, 265, 440, 270, 318, 350, 385)
		c.poly(0xc8722f, 420, 385, 482, 305, 502, 430)
		c.oval(0xdb8a3f, 385, 480, 128, 108, 0)
		c.line(0x3a2212, 8, 305, 468, 325, 482, 350, 470)
		c.line(0x3a2212, 8, 418, 470, 442, 482, 465, 466)
		c.poly(0xd9777a, 372, 502, 402, 502, 387, 520)
		c.line(0x3a2212, 5, 387, 520, 370, 536)
		c.line(0x3a2212, 5, 387, 520, 404, 536)
		for i := range 3 {
			d := float64(i) * 16
			c.line(0xf3e3cf, 3, 330, 510+d*.6, 225, 495+d)
			c.line(0xf3e3cf, 3, 445, 510+d*.6, 552, 492+d)
		}
	case "server":
		c = newCanvas(1000, 1000, 0x10151b)
		c.poly(0x1d252e, 130, 50, 870, 50, 870, 960, 130, 960)
		for i := range 7 {
			y := 85 + float64(i)*122
			c.poly(0x303b47, 165, y, 835, y, 835, y+102, 165, y+102)
			for k := range 8 {
				x := 190 + float64(k)*56
				c.poly(0x151b22, x, y+18, x+42, y+18, x+42, y+84, x, y+84)
				if (i+k)%5 != 0 {
					c.oval(0x3ddc84, x+21, y+72, 5, 5, 0)
				}
			}
			col := uint32(0x3ddc84)
			if i == 4 {
				col = 0xffb02e
			}
			c.oval(col, 690, y+50, 11, 11, 0)
			c.line(0x566472, 7, 725, y+34, 805, y+34)
			c.line(0x566472, 7, 725, y+66, 805, y+66)
		}
		c.line(0x3a7bd5, 13, 850, 130, 930, 300, 900, 560, 850, 620)
		c.line(0xe0a800, 13, 850, 250, 955, 470, 925, 760, 850, 860)
	case "cactus":
		c = newCanvas(900, 1100, 0xf0c9a4)
		c.oval(0xf7e3c5, 640, 260, 150, 150, 0)
		c.poly(0xd59a6c, 0, 860, 900, 830, 900, 1100, 0, 1100)
		c.line(0x3f7d4e, 84, 450, 560, 250, 560, 250, 390)
		c.line(0x3f7d4e, 84, 450, 640, 655, 640, 655, 440)
		c.line(0x4b9160, 168, 450, 300, 450, 820)
		for i := range 3 {
			x := 405 + float64(i)*45
			c.line(0x3a7448, 6, x, 280, x, 800)
		}
		for i := range 11 {
			y := 290 + float64(i)*46
			c.line(0xf7f0dc, 4, 372, y, 350, y-12)
			c.line(0xf7f0dc, 4, 528, y+20, 550, y+8)
		}
		c.oval(0xe8517a, 450, 208, 46, 34, 0)
		c.oval(0xffd166, 450, 205, 17, 14, 0)
		c.poly(0xb5532f, 300, 800, 600, 800, 565, 1020, 335, 1020)
		c.poly(0xc9633b, 280, 775, 620, 775, 620, 832, 280, 832)
	case "pizza":
		c = newCanvas(1000, 850, 0x33414c)
		c.poly(0xc7a67c, 90, 60, 910, 60, 910, 800, 90, 800)
		c.poly(0xb7946a, 110, 80, 890, 80, 890, 780, 110, 780)
		c.oval(0xc98a42, 500, 430, 335, 335, 0)
		c.oval(0xe6b04f, 500, 430, 295, 295, 0)
		for i := range 30 {
			a, d := float64(i)*2.4, 49*math.Sqrt(float64(i))
			x, y := 500+math.Cos(a)*d, 430+math.Sin(a)*d
			switch i % 3 {
			case 0:
				c.oval(0xb23a2a, x, y, 37, 37, 0)
				c.oval(0xc65140, x-5, y-5, 25, 25, 0)
			case 1:
				c.poly(0xffe17a, x-27, y+17, x+27, y+17, x+14, y-17, x-14, y-17)
			default:
				c.oval(0x4d7d3a, x, y, 21, 10, a)
			}
		}
		c.poly(0xb7946a, 500, 430, 880, 250, 880, 560)
		c.line(0x8d6d48, 3, 560, 420, 790, 330)
	case "fridge": // nothing but mustard
		c = newCanvas(800, 1000, 0x59636b)
		c.poly(0xdfe6ea, 110, 40, 690, 40, 690, 970, 110, 970)
		c.poly(0xf7fbfd, 150, 80, 650, 80, 650, 930, 150, 930)
		c.oval(0xfff6cf, 400, 130, 70, 24, 0)
		for _, y := range []float64{330, 560, 760} {
			c.line(0x9fb2bd, 10, 155, y, 645, y)
		}
		c.poly(0xf2b705, 350, 420, 450, 420, 462, 552, 338, 552)
		c.poly(0xc8452d, 368, 382, 432, 382, 444, 422, 356, 422)
		c.poly(0xfdf6e0, 352, 458, 448, 458, 453, 522, 347, 522)
		c.poly(0xe3edf2, 170, 785, 630, 785, 630, 915, 170, 915)
		c.line(0x9fb2bd, 8, 340, 812, 460, 812)
	case "grid": // noughts and crosses, plus triangles
		c = newCanvas(900, 900, 0xf7f6f0)
		for i := 0.0; i <= 900; i += 100 {
			c.line(0x9db7d8, 2, i, 0, i, 900)
			c.line(0x9db7d8, 2, 0, i, 900, i)
		}
		for _, p := range [][2]float64{{3, 3}, {4, 4}, {5, 5}, {6, 6}, {7, 7}, {3, 5}, {5, 3}} {
			x, y := p[0]*100, p[1]*100
			c.line(0x26439c, 9, x+22, y+22, x+78, y+78)
			c.line(0x26439c, 9, x+78, y+22, x+22, y+78)
		}
		for _, p := range [][2]float64{{2, 2}, {4, 3}, {5, 4}, {6, 4}} {
			c.oval(0xc0392b, p[0]*100+50, p[1]*100+50, 32, 32, 0)
			c.oval(0xf7f6f0, p[0]*100+50, p[1]*100+50, 23, 23, 0)
		}
		for _, p := range [][2]float64{{1, 6}, {2, 6}, {3, 7}} {
			x, y := p[0]*100, p[1]*100
			c.line(0x2e8b57, 9, x+50, y+20, x+80, y+76, x+20, y+76, x+50, y+20)
		}
	case "soup":
		c = newCanvas(1000, 800, 0x8d3f3a)
		c.oval(0x74322e, 500, 430, 370, 340, 0)
		c.oval(0xf1ede3, 500, 405, 365, 335, 0)
		c.oval(0xc88f3f, 500, 405, 290, 265, 0)
		for i := range 34 {
			a, d := float64(i)*2.4, 45*math.Sqrt(float64(i))
			x, y := 500+math.Cos(a)*d*.95, 405+math.Sin(a)*d*.88
			switch i % 4 {
			case 0:
				c.oval(0xf0d98a, x, y, 32, 25, a)
			case 1:
				c.oval(0xe8772e, x, y, 19, 19, 0)
			case 2:
				c.oval(0x6b4a2c, x, y, 25, 11, a)
			default:
				c.oval(0x4f6f2f, x, y, 5, 8, a)
			}
		}
	case "sunset":
		c = newCanvas(1400, 900, 0x2c2a4a)
		bands := []uint32{0x3c3157, 0x5a3a63, 0x86476a, 0xb5566a, 0xdb6d5f, 0xf08c58, 0xf8b065}
		for i, col := range bands {
			y := 170 + float64(i)*78
			c.poly(col, 0, y, 1400, y-30, 1400, 900, 0, 900)
		}
		c.oval(0xffe2a0, 860, 610, 80, 80, 0)
		c.poly(0x241d33, 0, 700, 420, 680, 800, 712, 1400, 676, 1400, 900, 0, 900)
		c.poly(0x18141f, 60, 260, 330, 260, 330, 900, 60, 900)
		for y := range 9 {
			for x := range 4 {
				col := uint32(0x2a2433)
				if (x*7+y*5)%6 == 0 {
					col = 0xf6cf73
				}
				l, t := 85+float64(x)*60, 290+float64(y)*62
				c.poly(col, l, t, l+36, t, l+36, t+34, l, t+34)
			}
		}
	case "mountains":
		c = newCanvas(1400, 860, 0xa9cbe4)
		c.poly(0x8ba6bd, 0, 520, 230, 300, 420, 450, 700, 180, 960, 430, 1180, 290, 1400, 480, 1400, 860, 0, 860)
		c.poly(0xf5f8fa, 700, 180, 610, 268, 660, 262, 700, 300, 745, 258, 792, 268)
		c.poly(0x5d7a72, 0, 640, 300, 480, 620, 640, 900, 500, 1400, 680, 1400, 860, 0, 860)
		c.poly(0x3f5a45, 0, 760, 500, 690, 900, 770, 1400, 720, 1400, 860, 0, 860)
		for i := range 15 {
			x, y := 40+float64(i)*95, 770-float64(i*37%50)
			c.poly(0x274031, x, y-90, x+30, y, x-30, y)
		}
	}
	return c.process()
}

// egg is for the old threads.
func egg(i int) (*media.Image, error) {
	c := newCanvas(700, 700, []uint32{0x31445a, 0x5a3340, 0x36553f, 0x5b5030, 0x443a5e}[i%5])
	c.oval(0xefe3cc, 350, 390, 165, 205, 0)
	c.oval(0xefe3cc, 350, 320, 130, 170, 0)
	for k := range 9 {
		a := float64(k)*2.4 + float64(i)
		c.oval(0xb59a72, 350+math.Cos(a)*float64(k)*13, 390+math.Sin(a)*float64(k)*16, 9, 7, a)
	}
	return c.process()
}

func avatar(i int) (*media.Image, error) {
	bg := []uint32{0x1d3557, 0x9b2226, 0xe9a03b, 0x555555, 0x5b8c5a, 0x7b5ea7}[i]
	c := newCanvas(300, 300, bg)
	c.oval(0xf4d9b8, 150, 160, 92, 100+float64(i)*3, 0)
	look := float64(i%3-1) * 10
	c.oval(0x1a1a1a, 115+look, 145, 11, 13, 0)
	c.oval(0x1a1a1a, 185+look, 145, 11, 13, 0)
	c.line(0x1a1a1a, 7, 112, 205, 150, 205+float64(i%3)*12, 188, 205-float64(i%2)*14)
	if i%2 == 0 {
		c.poly(0x30241c, 52, 120, 70, 50, 150, 26, 232, 52, 250, 120, 190, 92, 110, 96)
	}
	return c.process()
}
