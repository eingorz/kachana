package web

import (
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strconv"
)

var hexColor = regexp.MustCompile(`^#[0-9a-f]{6}$`)

type rgb [3]float64 // linear light, 0-1

func parseHex(s string) rgb {
	n, _ := strconv.ParseUint(s[1:], 16, 32)
	var c rgb
	for i := range c {
		v := float64(n>>(16-8*i)&255) / 255
		if v <= 0.04045 {
			c[i] = v / 12.92
		} else {
			c[i] = math.Pow((v+0.055)/1.055, 2.4)
		}
	}
	return c
}

func (c rgb) hex() string {
	out := "#"
	for _, v := range c {
		v = min(max(v, 0), 1)
		if v <= 0.0031308 {
			v *= 12.92
		} else {
			v = 1.055*math.Pow(v, 1/2.4) - 0.055
		}
		out += fmt.Sprintf("%02x", int(math.Round(v*255)))
	}
	return out
}

func (c rgb) luminance() float64 { return 0.2126*c[0] + 0.7152*c[1] + 0.0722*c[2] }

func contrast(a, b rgb) float64 {
	x, y := a.luminance(), b.luminance()
	return (max(x, y) + 0.05) / (min(x, y) + 0.05)
}

func (c rgb) oklab() (l, a, b float64) {
	x := math.Cbrt(0.4122214708*c[0] + 0.5363325363*c[1] + 0.0514459929*c[2])
	y := math.Cbrt(0.2119034982*c[0] + 0.6806995451*c[1] + 0.1073969566*c[2])
	z := math.Cbrt(0.0883024619*c[0] + 0.2817188376*c[1] + 0.6299787005*c[2])
	return 0.2104542553*x + 0.7936177850*y - 0.0040720468*z,
		1.9779984951*x - 2.4285922050*y + 0.4505937099*z,
		0.0259040371*x + 0.7827717662*y - 0.8086757660*z
}

func fromOklab(l, a, b float64) rgb {
	x := math.Pow(l+0.3963377774*a+0.2158037573*b, 3)
	y := math.Pow(l-0.1055613458*a-0.0638541728*b, 3)
	z := math.Pow(l-0.0894841775*a-1.2914855480*b, 3)
	return rgb{
		4.0767416621*x - 3.3077115913*y + 0.2309699292*z,
		-1.2684380046*x + 2.6097574011*y - 0.3413193965*z,
		-0.0041960863*x - 0.7034186147*y + 1.7076147010*z,
	}
}

func (c rgb) inGamut() bool {
	for _, v := range c {
		if v < -0.0005 || v > 1.0005 {
			return false
		}
	}
	return true
}

// readable keeps the hue and moves the lightness until the colour has enough
// contrast against the background.
func readable(c, bg rgb) rgb {
	step := 0.01
	if bg.luminance() > 0.5 {
		step = -step
	}
	l, a, b := c.oklab()
	for contrast(c, bg) < 5 && l >= 0 && l <= 1 {
		l += step
		chroma := 1.0
		c = fromOklab(l, a, b)
		for !c.inGamut() && chroma > 0 {
			chroma -= 0.05
			c = fromOklab(l, a*chroma, b*chroma)
		}
	}
	return parseHex(c.hex())
}

// lit sets the lightness and keeps the hue, with as much colour as fits.
func lit(c rgb, l float64) rgb {
	_, a, b := c.oklab()
	for chroma := 1.0; chroma > 0; chroma -= 0.02 {
		if c = fromOklab(l, a*chroma, b*chroma); c.inGamut() {
			return c
		}
	}
	return fromOklab(l, 0, 0)
}

// Backgrounds of the two themes, the same as in app.css.
const (
	lightBG = "#fafaf6"
	darkBG  = "#000000"
)

func accentVars(accent, bg string) string {
	c := parseHex(accent)
	if bg == darkBG {
		c = lit(c, 0.82) // every accent shines the same on black
	}
	c = readable(c, parseHex(bg))
	// Text needs a dark accent on a light page, a button can stay bright.
	return "--accent:" + c.hex() + ";--fill:" + lit(parseHex(accent), 0.82).hex() + ";--on-fill:#000000"
}

// accentCSS is a small stylesheet per colour; the CSP allows no inline styles.
func (s *Server) accentCSS(w http.ResponseWriter, r *http.Request) {
	c := "#" + r.PathValue("color")
	if !hexColor.MatchString(c) {
		http.NotFound(w, r)
		return
	}
	light, dark := accentVars(c, lightBG), accentVars(c, darkBG)
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	fmt.Fprintf(w, ":root{%s}\n:root[data-theme=dark]{%s}\n@media (prefers-color-scheme:dark){:root[data-theme=system]{%s}}\n", light, dark, dark)
}

// mascotCSS paints the outline of static/mascot.* in the text colour, so the
// file can be replaced by any SVG or PNG with a transparent background.
func (s *Server) mascotCSS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	m := `url("` + s.mascot + "?v=" + s.version + `") center bottom / contain no-repeat`
	fmt.Fprintf(w, ".mascot{-webkit-mask:%s;mask:%s}\n", m, m)
}
