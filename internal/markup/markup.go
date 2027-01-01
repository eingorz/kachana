// Package markup turns the plain text of a post into safe HTML: greentext,
// >>quotes, links, @mentions and :reactions:. Nothing else is interpreted.
package markup

import (
	"html"
	"html/template"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

var (
	token   = regexp.MustCompile(`>>\d{1,18}|https?://[^\s<>"]+`)
	quoteAt = regexp.MustCompile(`^\s*>>\d`)
	// A mention starts a word, so e-mail addresses and links do not count.
	mention = regexp.MustCompile(`(?:^|[\s("'„“,;:\[])@([\p{Latin}0-9][\p{Latin}0-9_.-]{1,23})`)
	emote   = regexp.MustCompile(`:([A-Za-z0-9_]{2,24}):`)
)

const (
	maxRefs     = 100
	maxMentions = 20
)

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

// Mentions lists the lower-case names after @ in body. A name may end with
// a dot, so "@pepa." gives both "pepa." and "pepa".
func Mentions(body string) []string {
	var out []string
	seen := map[string]bool{}
	// Same as in Render: what is inside a link does not count.
	body = token.ReplaceAllString(body, "x")
	for _, m := range mention.FindAllStringSubmatch(body, maxMentions) {
		for _, n := range mentioned(m[1]) {
			if n = strings.ToLower(n); !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	return out
}

var mentionable = regexp.MustCompile(`^[\p{Latin}0-9][\p{Latin}0-9_.-]{1,23}$`)

// CanMention reports whether @name leads to the person of that name.
func CanMention(name string) bool { return mentionable.MatchString(name) }

// mentioned returns what the text after @ can stand for, longest first.
func mentioned(s string) []string {
	out := []string{s}
	if short := strings.TrimRight(s, "._-"); short != s && utf8.RuneCountInString(short) >= 2 {
		out = append(out, short)
	}
	return out
}

// Quote describes where a >>number leads. An empty Href is a dead quote.
type Quote struct {
	Href  string
	Label string // shown after the number, e.g. "(OP)"
}

// Resolver looks up what the text refers to. A nil function means that the
// thing is left as plain text; without Quote every quote is dead.
type Resolver struct {
	Quote func(id int64) Quote
	// User returns the name of the account, "" when there is none.
	User func(name string) string
	// Emote returns the address of the image, "" when there is none.
	Emote func(name string) string
}

// Render escapes body and marks up quotes, greentext and links.
func Render(body string, quote func(id int64) Quote) template.HTML {
	return Resolver{Quote: quote}.Render(body)
}

// Render escapes body and marks it up.
func (r Resolver) Render(body string) template.HTML {
	var b strings.Builder
	for i, line := range strings.Split(body, "\n") {
		if i > 0 {
			b.WriteString("<br>")
		}
		green := isGreen(line)
		if green {
			b.WriteString(`<span class="green">`)
		}
		r.line(&b, line)
		if green {
			b.WriteString(`</span>`)
		}
	}
	return template.HTML(b.String())
}

func isGreen(line string) bool {
	return strings.HasPrefix(strings.TrimLeft(line, " \t\u00a0"), ">") && !quoteAt.MatchString(line)
}

// Preview is a shortened version that keeps lines and greentext, without links.
func Preview(body string, max int) template.HTML {
	var b strings.Builder
	for line := range strings.Lines(body) {
		text := Excerpt(line, max)
		if text == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("<br>")
		}
		if isGreen(text) {
			b.WriteString(`<span class="green">` + html.EscapeString(text) + `</span>`)
		} else {
			b.WriteString(html.EscapeString(text))
		}
		if max -= utf8.RuneCountInString(text); max <= 0 {
			break
		}
	}
	return template.HTML(b.String())
}

// part is a piece of a line that becomes a tag.
type part struct {
	from, to int
	write    func(b *strings.Builder)
}

// parts finds everything to mark up, in order and without overlaps. Quotes and
// links win, so nothing inside an address is touched.
func (r Resolver) parts(line string) []part {
	var out []part
	for _, m := range token.FindAllStringIndex(line, -1) {
		s := line[m[0]:m[1]]
		if strings.HasPrefix(s, ">>") {
			out = append(out, part{m[0], m[1], func(b *strings.Builder) { r.quote(b, s) }})
		} else {
			out = append(out, part{m[0], m[1], func(b *strings.Builder) { link(b, s) }})
		}
	}
	add := func(p part) {
		for _, o := range out {
			if p.from < o.to && o.from < p.to {
				return
			}
		}
		out = append(out, p)
	}
	if r.User != nil {
		for _, m := range mention.FindAllStringSubmatchIndex(line, -1) {
			for _, n := range mentioned(line[m[2]:m[3]]) {
				if name := r.User(n); name != "" {
					add(part{m[2] - 1, m[2] + len(n), func(b *strings.Builder) {
						b.WriteString(`<a class="mention" href="/u/` + html.EscapeString(url.PathEscape(name)) + `">@` + html.EscapeString(name) + `</a>`)
					}})
					break
				}
			}
		}
	}
	if r.Emote != nil {
		for _, m := range emote.FindAllStringSubmatchIndex(line, -1) {
			name := strings.ToLower(line[m[2]:m[3]])
			if src := r.Emote(name); src != "" {
				add(part{m[0], m[1], func(b *strings.Builder) {
					b.WriteString(`<img class="emote" src="` + html.EscapeString(src) + `" alt=":` + name + `:" title=":` + name + `:">`)
				}})
			}
		}
	}
	slices.SortFunc(out, func(a, b part) int { return a.from - b.from })
	return out
}

func (r Resolver) line(b *strings.Builder, line string) {
	pos := 0
	for _, p := range r.parts(line) {
		b.WriteString(html.EscapeString(line[pos:p.from]))
		p.write(b)
		pos = p.to
	}
	b.WriteString(html.EscapeString(line[pos:]))
}

func (r Resolver) quote(b *strings.Builder, s string) {
	id, _ := strconv.ParseInt(s[2:], 10, 64)
	n := strconv.FormatInt(id, 10)
	var q Quote
	if r.Quote != nil {
		q = r.Quote(id)
	}
	if q.Href == "" {
		b.WriteString(`<span class="quote dead">&gt;&gt;` + n + `</span>`)
		return
	}
	b.WriteString(`<a class="quote" data-post="` + n + `" href="` + html.EscapeString(q.Href) + `">&gt;&gt;` + n)
	if q.Label != "" {
		b.WriteString(" " + html.EscapeString(q.Label))
	}
	b.WriteString(`</a>`)
}

func link(b *strings.Builder, s string) {
	link := strings.TrimRight(s, ".,;:!?'")
	if strings.HasSuffix(link, ")") && !strings.Contains(link, "(") {
		link = strings.TrimRight(link, ")")
	}
	e := html.EscapeString(link)
	b.WriteString(`<a href="` + e + `" target="_blank" rel="noopener noreferrer nofollow">` + e + `</a>`)
	b.WriteString(html.EscapeString(s[len(link):]))
}

// Excerpt is a single-line shortened version for lists.
func Excerpt(body string, max int) string {
	r := []rune(strings.Join(strings.Fields(body), " "))
	if len(r) <= max {
		return string(r)
	}
	return strings.TrimSpace(string(r[:max])) + "…"
}
