// Package css checks a stylesheet written by an admin. It must not load
// anything from other servers and it has to be complete, because a missing
// bracket silently drops the rest. The Content-Security-Policy of the site
// blocks foreign addresses too; the check is there to say so in advance.
package css

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

const MaxBytes = 100_000

type Reason string

const (
	TooLong Reason = "error.css_long"
	Syntax  Reason = "error.css_syntax"
	Import  Reason = "error.css_import"
	Foreign Reason = "error.css_foreign"
)

// Error says what is wrong and where. What is the offending address or rule.
type Error struct {
	Reason Reason
	Line   int
	What   string
}

func (e *Error) Error() string { return fmt.Sprintf("line %d: %s %q", e.Line, e.Reason, e.What) }

// Strings inside these functions are addresses.
var loads = map[string]bool{"url": true, "src": true, "image": true, "image-set": true, "-webkit-image-set": true}

// foreign matches a string that would lead away wherever it ends up, for
// example through a custom property.
var foreign = regexp.MustCompile(`(?i)^([/\\]{2}|(https?|wss?|ftp|file|data|blob|javascript):)`)

// clean does to an address what a browser does before reading it.
func clean(u string) string {
	u = strings.TrimFunc(u, func(r rune) bool { return r <= ' ' })
	return strings.NewReplacer("\t", "", "\n", "", "\r", "").Replace(u)
}

// local accepts "/path" on this server and "#fragment".
func local(u string) bool {
	u = clean(u)
	return strings.HasPrefix(u, "#") || strings.HasPrefix(u, "/") && (len(u) == 1 || u[1] != '/' && u[1] != '\\')
}

type scanner struct {
	s  string
	at int
}

func (c *scanner) fail(r Reason, at int, what string) error {
	if utf8.RuneCountInString(what) > 80 {
		what = string([]rune(what)[:80]) + "…"
	}
	return &Error{r, 1 + strings.Count(c.s[:min(at, len(c.s))], "\n"), what}
}

func (c *scanner) peek(n int) byte {
	if c.at+n < len(c.s) {
		return c.s[c.at+n]
	}
	return 0
}

func space(b byte) bool { return b == ' ' || b == '\n' || b == '\t' }

func hexDigit(b byte) bool {
	return b >= '0' && b <= '9' || b >= 'a' && b <= 'f' || b >= 'A' && b <= 'F'
}

// escape reads what follows a backslash.
func (c *scanner) escape() string {
	n := 0
	for n < 6 && hexDigit(c.peek(n)) {
		n++
	}
	if n == 0 {
		r, size := utf8.DecodeRuneInString(c.s[c.at:])
		c.at += size
		return string(r)
	}
	v, _ := strconv.ParseUint(c.s[c.at:c.at+n], 16, 32)
	if c.at += n; space(c.peek(0)) {
		c.at++
	}
	return string(rune(v))
}

func nameByte(b byte) bool {
	return b == '-' || b == '_' || b >= 0x80 || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

func (c *scanner) nameHere() bool {
	return nameByte(c.peek(0)) || c.peek(0) == '\\' && c.at+1 < len(c.s) && c.peek(1) != '\n'
}

// name reads an identifier; numbers with units are read the same way.
func (c *scanner) name() string {
	var b strings.Builder
	for c.nameHere() {
		if ch := c.s[c.at]; ch != '\\' {
			b.WriteByte(ch)
			c.at++
			continue
		}
		c.at++
		b.WriteString(c.escape())
	}
	return strings.ToLower(b.String())
}

// str reads a string with its quotes.
func (c *scanner) str() (string, bool) {
	quote := c.s[c.at]
	c.at++
	var b strings.Builder
	for c.at < len(c.s) {
		ch := c.s[c.at]
		c.at++
		switch {
		case ch == quote:
			return b.String(), true
		case ch == '\n':
			return b.String(), false
		case ch == '\\' && c.at < len(c.s) && c.s[c.at] == '\n':
			c.at++
		case ch == '\\' && c.at < len(c.s):
			b.WriteString(c.escape())
		default:
			b.WriteByte(ch)
		}
	}
	return b.String(), false
}

// address reads the rest of url(...) without quotes.
func (c *scanner) address() (string, bool) {
	var b strings.Builder
	for c.at < len(c.s) {
		ch := c.s[c.at]
		c.at++
		switch {
		case ch == ')':
			return b.String(), true
		case space(ch):
			for space(c.peek(0)) {
				c.at++
			}
			if c.peek(0) != ')' {
				return b.String(), false
			}
		case ch == '"' || ch == '\'' || ch == '(' || ch < ' ' || ch == 0x7f || ch == '\\' && c.peek(0) == '\n':
			return b.String(), false
		case ch == '\\' && c.at < len(c.s):
			b.WriteString(c.escape())
		default:
			b.WriteByte(ch)
		}
	}
	return b.String(), false
}

// Check returns the text to store, or an *Error.
func Check(text string) (string, error) {
	text = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\f", "\n").Replace(text)
	c := &scanner{s: text}
	if len(text) > MaxBytes {
		return "", c.fail(TooLong, 0, "")
	}
	if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return "", c.fail(Syntax, 0, "")
	}
	type bracket struct {
		close byte
		fn    string
		at    int
	}
	var open []bracket
	push := func(end byte, fn string, at int) { open = append(open, bracket{end, fn, at}) }
	for c.at < len(text) {
		at, ch := c.at, text[c.at]
		switch {
		case ch == '/' && c.peek(1) == '*':
			n := strings.Index(text[at+2:], "*/")
			if n < 0 {
				return "", c.fail(Syntax, at, "/*")
			}
			c.at += n + 4
		case ch == '"' || ch == '\'':
			s, ok := c.str()
			if !ok {
				return "", c.fail(Syntax, at, text[at:at+1])
			}
			if len(open) > 0 && loads[open[len(open)-1].fn] && !local(s) || foreign.MatchString(clean(s)) {
				return "", c.fail(Foreign, at, s)
			}
		case ch == '@':
			c.at++
			if n := c.name(); n == "import" || n == "namespace" || n == "charset" {
				return "", c.fail(Import, at, "@"+n)
			}
		case c.nameHere():
			n := c.name()
			if c.peek(0) != '(' {
				continue
			}
			c.at++
			if n == "url" {
				start := c.at
				for space(c.peek(0)) {
					c.at++
				}
				if q := c.peek(0); q != '"' && q != '\'' {
					u, ok := c.address()
					if !ok {
						return "", c.fail(Syntax, at, "url(")
					}
					if !local(u) {
						return "", c.fail(Foreign, at, u)
					}
					continue
				}
				c.at = start
			}
			push(')', n, at)
		case ch == '(':
			push(')', "", at)
			c.at++
		case ch == '[':
			push(']', "", at)
			c.at++
		case ch == '{':
			push('}', "", at)
			c.at++
		case ch == ')' || ch == ']' || ch == '}':
			if len(open) == 0 || open[len(open)-1].close != ch {
				return "", c.fail(Syntax, at, text[at:at+1])
			}
			open = open[:len(open)-1]
			c.at++
		default:
			c.at++
		}
	}
	if len(open) > 0 {
		b := open[len(open)-1]
		return "", c.fail(Syntax, b.at, map[byte]string{')': "(", ']': "[", '}': "{"}[b.close])
	}
	return text, nil
}
