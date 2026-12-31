// Package fold makes texts comparable without regard to case and diacritics.
package fold

import (
	"strings"
	"unicode"
)

var plain = func() map[rune]rune {
	m := map[rune]rune{}
	for base, marked := range map[rune]string{
		'a': "àáâãäåāăąǎ", 'c': "çćĉċč", 'd': "ďđð", 'e': "èéêëēĕėęě", 'g': "ĝğġģ", 'h': "ĥħ", 'i': "ìíîïĩīĭįı",
		'j': "ĵ", 'k': "ķ", 'l': "ĺļľŀł", 'n': "ñńņňŋ", 'o': "òóôõöøōŏőǒ", 'r': "ŕŗř", 's': "śŝşšșß",
		't': "ţťŧț", 'u': "ùúûüũūŭůűųǔ", 'w': "ŵ", 'y': "ýÿŷ", 'z': "źżž",
	} {
		for _, r := range marked {
			m[r] = base
		}
	}
	return m
}()

// Rune returns the plain lower-case form, or -1 for a combining mark.
func Rune(r rune) rune {
	if r < 0x80 {
		if 'A' <= r && r <= 'Z' {
			r += 'a' - 'A'
		}
		return r
	}
	if unicode.Is(unicode.Mn, r) {
		return -1
	}
	r = unicode.ToLower(r)
	if p, ok := plain[r]; ok {
		return p
	}
	return r
}

func String(s string) string { return strings.Map(Rune, s) }

// Around cuts about max characters of s near the first place where one of the
// folded words is, on a single line.
func Around(s string, words []string, max int) string {
	text := []rune(strings.Join(strings.Fields(s), " "))
	if len(text) <= max {
		return string(text)
	}
	var folded strings.Builder
	at := []int{} // index into text by byte of folded
	for i, r := range text {
		if r = Rune(r); r >= 0 {
			n, _ := folded.WriteRune(r)
			for range n {
				at = append(at, i)
			}
		}
	}
	first := len(text)
	for _, w := range words {
		if i := strings.Index(folded.String(), w); i >= 0 && i < len(at) {
			first = min(first, at[i])
		}
	}
	from := 0
	if first < len(text) && first > max/2 {
		from = min(first-max/3, len(text)-max)
		for from > 0 && text[from-1] != ' ' {
			from--
		}
	}
	out := strings.TrimSpace(string(text[from:min(len(text), from+max)]))
	if from > 0 {
		out = "…" + out
	}
	if from+max < len(text) {
		out += "…"
	}
	return out
}
