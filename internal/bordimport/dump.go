package bordimport

import (
	"encoding/hex"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

// wanted lists the only columns that are ever kept; true = required. Anything
// else, including passwordhash and e-mail, is dropped inside the lexer.
var wanted = map[string]map[string]bool{
	"boardcategories": {"id": true, "categoryname": true},
	"boards":          {"id": true, "shortname": true, "longname": true, "categoryid": true},
	"users":           {"id": true, "username": true, "role": true, "pfpfilename": false, "postasanon": false, "is_banned": false, "bio": false},
	"posts":           {"id": true, "boardid": true, "userid": true, "content": true, "timestamp": true, "parentid": true, "attachment": false, "bumptimestamp": false},
}

type value struct {
	text string
	null bool
}

// row holds the wanted columns of one record.
type row struct {
	table string
	line  int
	cols  map[string]value
}

type dump struct {
	lx      *lexer
	db      string
	columns map[string][]string // from CREATE TABLE
	seen    map[string]bool     // tables
	home    *string             // the one database they are in
	open    bool                // START TRANSACTION without COMMIT
	noEnd   bool                // nothing in the dump marks its end
	next    int64               // AUTO_INCREMENT of posts
	emit    func(row) error
}

// readDump walks the statements of a dump. Only CREATE TABLE and INSERT of the
// BORD tables mean anything; the rest is skipped and nothing is executed.
func readDump(r io.Reader, emit func(row) error) (*dump, error) {
	d := &dump{lx: newLexer(r), columns: map[string][]string{}, seen: map[string]bool{}, emit: emit, noEnd: true}
	head, _ := d.lx.r.Peek(3)
	switch h := string(head); {
	case h == "\xef\xbb\xbf":
		d.lx.r.Discard(3)
	case strings.HasPrefix(h, "\xff\xfe"), strings.HasPrefix(h, "\xfe\xff"):
		return nil, d.lx.fail("charset")
	case strings.HasPrefix(h, "\x1f\x8b"), strings.HasPrefix(h, "PK"):
		return nil, newError("packed")
	}
	for {
		d.lx.drop = true
		t, err := d.lx.next()
		if err != nil {
			return nil, err
		}
		if t.kind == tEOF {
			break
		}
		if t.kind == tDelim {
			continue
		}
		if err := d.statement(t); err != nil {
			return nil, err
		}
	}
	if d.open || d.lx.wantsEnd && !d.lx.sawEnd {
		return nil, d.lx.fail("truncated")
	}
	for _, t := range []string{"boardcategories", "boards", "users", "posts"} {
		if !d.seen[t] {
			return nil, newError("no_table", t)
		}
	}
	d.noEnd = d.noEnd && !d.lx.sawEnd
	return d, nil
}

func (d *dump) statement(t token) error {
	if t.kind != tWord {
		return d.lx.fail("not_sql")
	}
	switch strings.ToUpper(t.text) {
	case "CREATE":
		return d.create()
	case "INSERT", "REPLACE":
		return d.insert()
	case "SET":
		return d.set()
	case "ALTER":
		return d.alter()
	case "USE":
		t, err := d.ident()
		if err != nil {
			return err
		}
		d.db, _ = t.name()
		return d.skip(t)
	case "START":
		d.open = true
	case "COMMIT", "ROLLBACK":
		d.open, d.noEnd = false, false
	case "DELIMITER":
		s, err := d.lx.restOfLine()
		if err != nil {
			return err
		}
		if s == "" {
			return d.lx.fail("not_sql")
		}
		d.lx.delim = s
		return nil
	case "UPDATE", "LOAD":
		return d.lx.fail("unsupported", strings.ToUpper(t.text))
	case "ANALYZE", "BEGIN", "CALL", "CHANGE", "CHECK", "DELETE", "DROP", "FLUSH", "GRANT",
		"LOCK", "OPTIMIZE", "SHOW", "TRUNCATE", "UNLOCK":
	default:
		return d.lx.fail("not_sql")
	}
	return d.skip(t)
}

// skip reads to the end of the statement, starting from its last read token.
func (d *dump) skip(t token) error { return d.scan(t, func(token) error { return nil }) }

func (d *dump) scan(t token, see func(token) error) (err error) {
	for {
		switch t.kind {
		case tDelim:
			return nil
		case tEOF:
			return d.lx.fail("truncated")
		}
		if err = see(t); err != nil {
			return err
		}
		if t, err = d.lx.next(); err != nil {
			return err
		}
	}
}

func (d *dump) set() error {
	d.lx.drop = false
	names := false
	return d.scan(token{kind: tWord, text: "SET"}, func(t token) error {
		if s, ok := t.name(); ok && names {
			names = false
			return d.lx.charset(s)
		}
		names = t.is("NAMES")
		if strings.Contains(strings.ToUpper(t.text), "NO_BACKSLASH_ESCAPES") {
			return d.lx.fail("escapes")
		}
		return nil
	})
}

// table reads an optionally qualified name. For a table the import does not
// need, the name comes back empty. The token after the name is returned too.
func (d *dump) table(t token) (string, token, error) {
	// drop is on, which would also swallow a "quoted" name.
	name, ok := t.name()
	if !ok || name == "" {
		return "", t, d.lx.fail("not_sql")
	}
	db := d.db
	d.lx.drop = false
	defer func() { d.lx.drop = true }()
	t, err := d.lx.next()
	if err == nil && t.punct(".") {
		if t, err = d.lx.next(); err != nil {
			return "", t, err
		}
		db = name
		if name, ok = t.name(); !ok {
			return "", t, d.lx.fail("not_sql")
		}
		t, err = d.lx.next()
	}
	name = strings.ToLower(name)
	if err != nil || wanted[name] == nil {
		return "", t, err
	}
	if d.home == nil {
		d.home = &db
	} else if *d.home != db {
		return "", t, d.lx.fail("two_dbs", name)
	}
	d.seen[name] = true
	return name, t, nil
}

// ident reads the next token with its text even when it is a quoted string.
func (d *dump) ident() (token, error) {
	d.lx.drop = false
	defer func() { d.lx.drop = true }()
	return d.lx.next()
}

func (d *dump) create() error {
	t, err := d.ident()
	if err != nil {
		return err
	}
	if !t.is("TABLE") {
		return d.skip(t)
	}
	if t, err = d.ident(); err != nil {
		return err
	}
	for t.is("IF") || t.is("NOT") || t.is("EXISTS") {
		if t, err = d.ident(); err != nil {
			return err
		}
	}
	name, t, err := d.table(t)
	if err != nil {
		return err
	}
	if name == "" {
		return d.skip(t)
	}
	if !t.punct("(") {
		return d.lx.fail("unsupported", "CREATE TABLE")
	}
	var cols []string
	for depth, first := 1, true; depth > 0; {
		if first {
			t, err = d.ident()
		} else {
			t, err = d.lx.next()
		}
		if err != nil {
			return err
		}
		if t.ended() {
			return d.lx.fail("truncated")
		}
		if first {
			c, ok := t.column()
			if !ok && t.kind == tWord && !indexWord(t.text) {
				c, ok = t.text, true
			}
			if ok {
				cols = append(cols, strings.ToLower(c))
			}
		}
		first = depth == 1 && t.punct(",")
		if t.punct("(") {
			depth++
		} else if t.punct(")") {
			depth--
		}
	}
	d.columns[name] = cols
	return d.options(name)
}

func indexWord(s string) bool {
	switch strings.ToUpper(s) {
	case "PRIMARY", "UNIQUE", "KEY", "INDEX", "FULLTEXT", "SPATIAL", "CONSTRAINT", "FOREIGN", "CHECK":
		return true
	}
	return false
}

func (d *dump) alter() error {
	t, err := d.ident()
	if err != nil {
		return err
	}
	if !t.is("TABLE") {
		return d.skip(t)
	}
	if t, err = d.ident(); err != nil {
		return err
	}
	name, t, err := d.table(t)
	if err != nil {
		return err
	}
	if name != "posts" || t.ended() {
		return d.skip(t)
	}
	return d.options(name)
}

// options skips the rest of a table definition but notes AUTO_INCREMENT=n of
// posts, so that numbers of deleted posts are not handed out again.
func (d *dump) options(table string) error {
	t, err := d.lx.next()
	if err != nil {
		return err
	}
	var a, b token
	return d.scan(t, func(t token) error {
		if table == "posts" && a.is("AUTO_INCREMENT") && b.punct("=") {
			if n, err := strconv.ParseInt(t.text, 10, 64); err == nil && n <= maxNumber {
				d.next = max(d.next, n)
			}
		}
		a, b = b, t
		return nil
	})
}

func (d *dump) insert() error {
	t, err := d.ident()
	if err != nil {
		return err
	}
	for t.is("LOW_PRIORITY") || t.is("DELAYED") || t.is("HIGH_PRIORITY") || t.is("IGNORE") || t.is("INTO") {
		if t, err = d.ident(); err != nil {
			return err
		}
	}
	table, t, err := d.table(t)
	if err != nil {
		return err
	}
	if table == "" {
		return d.skip(t)
	}
	cols := d.columns[table]
	if t.punct("(") {
		cols = nil
		for !t.punct(")") {
			if t, err = d.ident(); err != nil {
				return err
			}
			c, ok := t.name()
			if !ok {
				return d.lx.fail("damaged", table)
			}
			cols = append(cols, strings.ToLower(c))
			if t, err = d.lx.next(); err != nil {
				return err
			}
			if !t.punct(",") && !t.punct(")") {
				return d.lx.fail("damaged", table)
			}
		}
		if t, err = d.lx.next(); err != nil {
			return err
		}
	}
	if t.kind == tEOF {
		return d.lx.fail("truncated")
	}
	if !t.is("VALUES") && !t.is("VALUE") {
		return d.lx.fail("unsupported", "INSERT")
	}
	if cols == nil {
		return d.lx.fail("no_structure", table)
	}
	have := map[string]bool{}
	for _, c := range cols {
		if have[c] {
			return d.lx.fail("damaged", table)
		}
		have[c] = true
	}
	for c, required := range wanted[table] {
		if required && !have[c] {
			return d.lx.fail("no_column", table, c)
		}
	}
	for {
		if t, err = d.lx.next(); err != nil {
			return err
		}
		if t.kind == tEOF {
			return d.lx.fail("truncated")
		}
		if !t.punct("(") {
			return d.lx.fail("damaged", table)
		}
		r := row{table: table, line: d.lx.line, cols: map[string]value{}}
		for i, c := range cols {
			_, keep := wanted[table][c]
			v, end, err := d.value(table, c, keep)
			if err != nil {
				return err
			}
			if last := i == len(cols)-1; last != end.punct(")") {
				return d.lx.fail("row_length", table)
			}
			if keep {
				r.cols[c] = v
			}
		}
		if err := d.emit(r); err != nil {
			return err
		}
		if t, err = d.lx.next(); err != nil {
			return err
		}
		if t.punct(",") {
			continue
		}
		if t.kind == tDelim {
			return nil
		}
		if t.is("ON") || t.is("AS") { // ON DUPLICATE KEY UPDATE
			return d.skip(t)
		}
		if t.kind == tEOF {
			return d.lx.fail("truncated")
		}
		return d.lx.fail("damaged", table)
	}
}

// value reads one value and the comma or bracket after it.
func (d *dump) value(table, col string, keep bool) (v value, t token, err error) {
	bad := func() (value, token, error) {
		if t.kind == tEOF {
			return value{}, t, d.lx.fail("truncated")
		}
		return value{}, t, d.lx.fail("bad_value", table, col)
	}
	d.lx.drop = !keep
	defer func() { d.lx.drop = true }()
	if t, err = d.lx.next(); err != nil {
		return
	}
	if !keep {
		for depth, n := 0, 0; ; n++ {
			if t.ended() {
				return bad()
			}
			if depth == 0 && (t.punct(",") || t.punct(")")) {
				if n == 0 {
					return bad()
				}
				return
			}
			if t.punct("(") {
				depth++
			} else if t.punct(")") {
				depth--
			}
			if t, err = d.lx.next(); err != nil {
				return
			}
		}
	}
	if t.kind == tWord && t.text[0] == '_' { // charset introducer
		if s := strings.ToLower(t.text); s != "_binary" && !strings.HasPrefix(s, "_utf8") {
			return value{}, t, d.lx.fail("charset")
		}
		if t, err = d.lx.next(); err != nil {
			return
		}
	}
	minus := t.punct("-")
	if minus {
		if t, err = d.lx.next(); err != nil {
			return
		}
	}
	switch {
	case t.kind == tString && !minus:
		v.text = t.text
	case t.kind == tWord && t.is("NULL") && !minus:
		v.null = true
	case t.kind == tWord && len(t.text) > 2 && t.text[:2] == "0x" && !minus:
		b, err := hex.DecodeString(t.text[2:])
		if err != nil {
			return bad()
		}
		v.text = string(b)
	case t.kind == tWord && strings.Trim(t.text, "0123456789") == "":
		if v.text = t.text; minus {
			v.text = "-" + v.text
		}
	default:
		return bad()
	}
	if !utf8.ValidString(v.text) {
		return value{}, t, d.lx.fail("utf8", table, col)
	}
	if t, err = d.lx.next(); err != nil {
		return
	}
	if !t.punct(",") && !t.punct(")") {
		return bad()
	}
	return
}
