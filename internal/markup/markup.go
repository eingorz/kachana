// Package markup turns the plain text of a post into safe HTML: greentext,
// >>quotes and links. Nothing else is interpreted.
package markup

import (
	"html"
	"html/template"
	"regexp"
	"strconv"
	"strings"
)

var (
	token   = regexp.MustCompile(`>>\d{1,18}|https?://[^\s<>"]+`)
	quoteAt = regexp.MustCompile(`^\s*>>\d`)
)

const maxRefs = 100

// Refs lists the distinct post numbers quoted in body.
func Refs(body string) []int64 {
	var out []int64
	seen := map[int64]bool{}
	for _, m := range token.FindAllString(body, -1) {
		if !strings.HasPrefix(m, ">>") {
			continue
		}
		id, err := strconv.ParseInt(m[2:], 10, 64)
		if err != nil || id == 0 || seen[id] {
			continue
		}
		seen[id] = true
		if out = append(out, id); len(out) == maxRefs {
			break
		}
	}
	return out
}

// Quote describes where a >>number leads. An empty Href is a dead quote.
type Quote struct {
	Href  string
	Label string // shown after the number, e.g. "(OP)"
}

// Render escapes body and marks it up.
func Render(body string, resolve func(id int64) Quote) template.HTML {
	var b strings.Builder
	for i, line := range strings.Split(body, "\n") {
		if i > 0 {
			b.WriteString("<br>")
		}
		green := strings.HasPrefix(line, ">") && !quoteAt.MatchString(line)
		if green {
			b.WriteString(`<span class="green">`)
		}
		renderLine(&b, line, resolve)
		if green {
			b.WriteString(`</span>`)
		}
	}
	return template.HTML(b.String())
}

func renderLine(b *strings.Builder, line string, resolve func(int64) Quote) {
	pos := 0
	for _, m := range token.FindAllStringIndex(line, -1) {
		b.WriteString(html.EscapeString(line[pos:m[0]]))
		s := line[m[0]:m[1]]
		pos = m[1]
		if strings.HasPrefix(s, ">>") {
			id, _ := strconv.ParseInt(s[2:], 10, 64)
			n := strconv.FormatInt(id, 10)
			q := resolve(id)
			if q.Href == "" {
				b.WriteString(`<span class="quote dead">&gt;&gt;` + n + `</span>`)
				continue
			}
			b.WriteString(`<a class="quote" data-post="` + n + `" href="` + html.EscapeString(q.Href) + `">&gt;&gt;` + n)
			if q.Label != "" {
				b.WriteString(" " + html.EscapeString(q.Label))
			}
			b.WriteString(`</a>`)
			continue
		}
		link := strings.TrimRight(s, ".,;:!?'")
		if strings.HasSuffix(link, ")") && !strings.Contains(link, "(") {
			link = strings.TrimRight(link, ")")
		}
		e := html.EscapeString(link)
		b.WriteString(`<a href="` + e + `" target="_blank" rel="noopener noreferrer nofollow">` + e + `</a>`)
		b.WriteString(html.EscapeString(s[len(link):]))
	}
	b.WriteString(html.EscapeString(line[pos:]))
}

// Excerpt is a single-line shortened version for lists.
func Excerpt(body string, max int) string {
	r := []rune(strings.Join(strings.Fields(body), " "))
	if len(r) <= max {
		return string(r)
	}
	return strings.TrimSpace(string(r[:max])) + "…"
}
