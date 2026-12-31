package bordimport

import (
	"bufio"
	"errors"
	"io"
	"strings"
)

type tokenKind int

const (
	tEOF    tokenKind = iota
	tDelim            // end of a statement
	tWord             // bare word or number
	tIdent            // `quoted`
	tString           // 'text' or "text"
	tPunct
)

type token struct {
	kind tokenKind
	text string
}

func (t token) is(word string) bool { return t.kind == tWord && strings.EqualFold(t.text, word) }
func (t token) punct(p string) bool { return t.kind == tPunct && t.text == p }
func (t token) ended() bool         { return t.kind == tEOF || t.kind == tDelim }
func (t token) name() (string, bool) {
	return t.text, t.kind == tWord || t.kind == tIdent || t.kind == tString
}
func (t token) column() (string, bool) { return t.text, t.kind == tIdent || t.kind == tString }

const maxToken = 16 << 20

// lexer splits a dump into tokens without ever holding more than one of them.
type lexer struct {
	r     *bufio.Reader
	line  int
	delim string
	// drop makes string contents vanish while they are read. It is on for
	// everything the import does not need, passwords and e-mails above all.
	drop bool

	// A dump that names its tool in the header also has a known last line.
	wantsEnd, sawEnd bool
}

func newLexer(r io.Reader) *lexer {
	return &lexer{r: bufio.NewReaderSize(r, 64<<10), line: 1, delim: ";"}
}

func (l *lexer) fail(key string, args ...any) error {
	return newError(key, append([]any{l.line}, args...)...)
}

func (l *lexer) read() (byte, error) {
	c, err := l.r.ReadByte()
	if c == '\n' && err == nil {
		l.line++
	}
	return c, err
}

// readErr turns an unexpected end into "truncated" and keeps real I/O errors.
func (l *lexer) readErr(err error) error {
	if errors.Is(err, io.EOF) {
		return l.fail("truncated")
	}
	return wrapError(err, "read")
}

func (l *lexer) at(s string) bool {
	b, _ := l.r.Peek(len(s))
	return string(b) == s
}

func space(c byte) bool { return c <= ' ' }

func wordByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '$' || c == '@' || c >= 0x80
}

func (l *lexer) next() (token, error) {
	for {
		b, err := l.r.Peek(1)
		if len(b) == 0 {
			if errors.Is(err, io.EOF) {
				return token{}, nil
			}
			return token{}, l.readErr(err)
		}
		c := b[0]
		switch {
		case space(c):
			l.read()
		case l.at(l.delim):
			l.r.Discard(len(l.delim))
			return token{kind: tDelim}, nil
		case c == '#' || l.at("--") && l.dashComment():
			s, err := l.restOfLine()
			if err != nil {
				return token{}, err
			}
			l.comment(s)
		case l.at("/*"):
			if err := l.blockComment(); err != nil {
				return token{}, err
			}
		case c == '\'' || c == '"':
			s, err := l.quoted(true)
			return token{tString, s}, err
		case c == '`':
			s, err := l.quoted(false)
			return token{tIdent, s}, err
		case wordByte(c):
			s, err := l.word()
			return token{tWord, s}, err
		default:
			l.read()
			return token{tPunct, string(rune(c))}, nil
		}
	}
}

// dashComment: MySQL wants whitespace after the two dashes.
func (l *lexer) dashComment() bool {
	b, _ := l.r.Peek(3)
	return len(b) == 2 || space(b[2])
}

func (l *lexer) comment(s string) {
	switch {
	case strings.HasPrefix(s, "-- MySQL dump"), strings.HasPrefix(s, "-- MariaDB dump"):
		l.wantsEnd = true
	case strings.HasPrefix(s, "-- Dump completed"):
		l.sawEnd = true
	}
}

// restOfLine returns at most the first 200 bytes.
func (l *lexer) restOfLine() (string, error) {
	var b []byte
	for {
		c, err := l.read()
		if errors.Is(err, io.EOF) || err == nil && c == '\n' {
			return strings.TrimSpace(string(b)), nil
		}
		if err != nil {
			return "", l.readErr(err)
		}
		if len(b) < 200 {
			b = append(b, c)
		}
	}
}

// blockComment skips /* */ including the /*!40101 */ kind. Those hold only
// session settings and hints; the ones that change how text reads are refused.
func (l *lexer) blockComment() error {
	l.r.Discard(2)
	var b []byte
	var prev byte
	for {
		c, err := l.read()
		if err != nil {
			return l.readErr(err)
		}
		if prev == '*' && c == '/' {
			break
		}
		if prev = c; len(b) < 1000 {
			b = append(b, c)
		}
	}
	if len(b) == 0 || b[0] != '!' && !strings.HasPrefix(string(b), "M!") {
		return nil
	}
	f := strings.Fields(strings.TrimSuffix(string(b), "*"))
	for i, w := range f {
		if strings.EqualFold(w, "NAMES") && i > 0 && strings.EqualFold(f[i-1], "SET") && i+1 < len(f) {
			if err := l.charset(strings.Trim(f[i+1], `'";,`)); err != nil {
				return err
			}
		}
		if strings.Contains(strings.ToUpper(w), "NO_BACKSLASH_ESCAPES") {
			return l.fail("escapes")
		}
	}
	return nil
}

func (l *lexer) charset(name string) error {
	switch strings.ToLower(name) {
	case "utf8", "utf8mb3", "utf8mb4", "default":
		return nil
	}
	return l.fail("charset")
}

func (l *lexer) word() (string, error) {
	var b []byte
	for {
		p, err := l.r.Peek(1)
		if len(p) == 0 && !errors.Is(err, io.EOF) {
			return "", l.readErr(err)
		}
		if len(p) == 0 || !wordByte(p[0]) || l.delim != ";" && l.at(l.delim) {
			return string(b), nil
		}
		if len(b) == maxToken {
			return "", l.fail("huge")
		}
		if l.r.ReadByte(); !l.drop || len(b) < 64 {
			b = append(b, p[0])
		}
	}
}

// quoted reads a string or an identifier; a doubled quote stands for one.
func (l *lexer) quoted(escapes bool) (string, error) {
	start := l.line
	unfinished := func(err error) error {
		if errors.Is(err, io.EOF) {
			return newError("unclosed", start)
		}
		return l.readErr(err)
	}
	q, _ := l.read()
	var b []byte
	for {
		c, err := l.read()
		if err != nil {
			return "", unfinished(err)
		}
		var esc bool
		switch {
		case c == q:
			if p, _ := l.r.Peek(1); len(p) == 0 || p[0] != q {
				return string(b), nil
			}
			l.r.ReadByte()
		case c == '\\' && escapes:
			if c, err = l.read(); err != nil {
				return "", unfinished(err)
			}
			switch c {
			case '0':
				c = 0
			case 'b':
				c = '\b'
			case 'n':
				c = '\n'
			case 'r':
				c = '\r'
			case 't':
				c = '\t'
			case 'Z':
				c = 0x1a
			case '%', '_': // MySQL keeps the backslash here
				esc = true
			}
		}
		if l.drop {
			continue
		}
		if len(b) >= maxToken {
			return "", l.fail("huge")
		}
		if esc {
			b = append(b, '\\')
		}
		b = append(b, c)
	}
}
