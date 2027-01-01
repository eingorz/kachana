package web

import (
	"fmt"
	"html"
	"html/template"
	"math"
	"strings"

	"github.com/eingorz/kachana/internal/fold"
)

// Advance widths of Syne ExtraBold in hundredths of its size, for a-z, A-Z and
// 0-9. Letters with diacritics are as wide as the plain ones.
var (
	lowerWidth = [26]int{106, 110, 99, 110, 99, 67, 97, 101, 36, 36, 94, 36, 165, 100, 102, 106, 110, 56, 84, 63, 100, 92, 146, 98, 93, 90}
	upperWidth = [26]int{116, 114, 132, 130, 114, 113, 134, 128, 42, 100, 122, 94, 158, 130, 133, 118, 133, 123, 106, 110, 129, 116, 188, 114, 107, 120}
	digitWidth = [10]int{107, 53, 100, 106, 109, 102, 113, 115, 108, 116}
	otherWidth = map[rune]int{' ': 31, '.': 35, ',': 35, '-': 59, '_': 98, '&': 122, '!': 39, '?': 86, '\'': 30, '/': 62, ':': 35, '+': 78}
)

const wordmarkSpacing = -5 // as in app.css

// The caron of these letters stands behind them and would run into the next one,
// which made a b of an o after ť.
const (
	sideCarons = "ďťľĽ"
	caronSpace = 16
)

func wordWidth(s string) int {
	w := 0
	for _, r := range s {
		f := fold.Rune(r)
		n, known := otherWidth[f]
		switch {
		case f < 0:
			continue
		case 'a' <= f && f <= 'z' && r != f && strings.ToLower(string(r)) != string(r):
			n = upperWidth[f-'a']
		case 'a' <= f && f <= 'z':
			n = lowerWidth[f-'a']
		case '0' <= f && f <= '9':
			n = digitWidth[f-'0']
		case !known:
			n = 120 // from a system font
		}
		w += n + wordmarkSpacing
		if strings.ContainsRune(sideCarons, r) {
			w += caronSpace
		}
	}
	return w
}

// chop cuts a word that would make the whole name tiny.
func chop(word string) []string {
	const longest = 1500
	parts := min((wordWidth(word)+longest-1)/longest, 3)
	if parts < 2 {
		return []string{word}
	}
	r := []rune(word)
	var out []string
	for i := range parts {
		out = append(out, string(r[len(r)*i/parts:len(r)*(i+1)/parts]))
	}
	return out
}

// breakName splits the name into at most n lines, the longest as short as it
// gets.
func breakName(words []string, n int) ([]string, int) {
	all := strings.Join(words, " ")
	best, width := []string{all}, wordWidth(all)
	if n == 1 {
		return best, width
	}
	for i := 1; i < len(words); i++ {
		first := strings.Join(words[:i], " ")
		rest, w := breakName(words[i:], n-1)
		if w = max(w, wordWidth(first)); w < width {
			best, width = append([]string{first}, rest...), w
		}
	}
	return best, width
}

// spaced is the text as HTML with room behind the letters that need it.
func spaced(s string) string {
	var b strings.Builder
	wide := false
	for _, r := range s {
		if wide && r != ' ' {
			fmt.Fprintf(&b, `<tspan dx="%d">%s</tspan>`, caronSpace, html.EscapeString(string(r)))
		} else {
			b.WriteString(html.EscapeString(string(r)))
		}
		wide = strings.ContainsRune(sideCarons, r)
	}
	return b.String()
}

// wordmark draws the instance name as large as it fits, at most as large as in
// the design. It is an SVG, so it scales down on a phone like a picture.
func wordmark(name string) template.HTML {
	const (
		room  = 860.0
		pitch = 112 // between lines, with room for diacritics
	)
	var words []string
	for _, w := range strings.Fields(name) {
		words = append(words, chop(w)...)
	}
	var lines []string
	width, size := 0, 0.0
	for n, largest := range []float64{117, 96, 70} {
		l, w := breakName(words, n+1)
		if s := min(largest, room*100/float64(max(w, 1))); len(l) == n+1 && s > size {
			lines, width, size = l, w, s
		}
	}
	var b strings.Builder
	height := 100 + pitch*(len(lines)-1)
	px := func(units int) int { return int(math.Round(float64(units) * size / 100)) }
	fmt.Fprintf(&b, `<svg class="wordmark" viewBox="0 0 %d %d" width="%d" height="%d" aria-hidden="true">`,
		width, height, px(width), px(height))
	for i, l := range lines {
		fmt.Fprintf(&b, `<text x="0" y="%d">%s</text>`, pitch*i+82, spaced(l))
	}
	b.WriteString("</svg>")
	return template.HTML(b.String())
}

// ticks draws activity as thin vertical lines, at most 18 of them.
func ticks(n int) template.HTML {
	c := int(math.Round(float64(n) / 2.6))
	return bar(min(max(c, min(n, 1)), 18))
}

// bar draws c strokes.
func bar(c int) template.HTML {
	if c <= 0 {
		return `<span class="tk"></span>`
	}
	return template.HTML(fmt.Sprintf(`<svg class="tk" width="%d" height="9" aria-hidden="true"><path d="M.5 0%s"/></svg>`,
		c*4, strings.TrimSuffix(strings.Repeat("v9m4-9", c), "m4-9")))
}
