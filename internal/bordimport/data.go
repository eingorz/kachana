package bordimport

import (
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const maxNumber = 1 << 53

// anonymous posts have userid NULL in BORD. postasanon was only ever a saved
// preference, so a post with a userid was shown under the name.

type Role string

const (
	RoleUser  Role = "user"
	RoleAdmin Role = "admin"
)

// adminRole is the id BORD compares against in its code; the names in the
// roles table never decided anything.
const adminRole = 2

type Category struct {
	OldID    int64
	Name     string
	Position int
}

type Board struct {
	OldID    int64
	OldSlug  string // as in BORD
	Slug     string // a-z and 0-9, at most 12
	Name     string
	category int64
}

type User struct {
	OldID    int64
	Name     string
	Role     Role
	Banned   bool // forever, BORD knew no reason or end
	Bio      string
	PostAnon bool
	// CreatedAt is the time of the first signed post. Zero = unknown.
	CreatedAt time.Time
	Avatar    string // file name in uploads
	oldName   string
}

type Thread struct {
	Number    int64 // also the number of its first post
	CreatedAt time.Time
	BumpedAt  time.Time
	board     int64
}

type Post struct {
	Number    int64
	Thread    int64
	Anonymous bool
	Body      string // plain text, lines end with \n
	Refs      []int64
	CreatedAt time.Time
	File      string // file name in uploads
	user      int64
	stamp     string // time as written in the dump
}

// Data is a whole BORD, checked and in the order it should be written.
type Data struct {
	Categories []Category
	Boards     []Board
	Users      []User
	Threads    []Thread
	Posts      []Post
	// NextPost is the first number BORD has not used yet.
	NextPost int64

	orphans, nested, unknown []int64
	oddRoles                 []string
	noEnd                    bool
}

type oldPost struct {
	row
	id, board, user, parent int64
	hasUser, hasParent      bool
}

func (r row) damaged(col string) error { return newError("bad_value", r.line, r.table, col) }

func (r row) number(col string) (n int64, ok bool, err error) {
	v, exists := r.cols[col]
	if !exists || v.null {
		return 0, false, nil
	}
	n, err = strconv.ParseInt(strings.TrimSpace(v.text), 10, 64)
	if err != nil || n < 0 || n > maxNumber {
		return 0, false, r.damaged(col)
	}
	return n, true, nil
}

func (r row) flag(col string) (bool, error) {
	n, _, err := r.number(col)
	return n != 0, err
}

// text drops NUL bytes and turns the CRLF of web forms into plain newlines.
func (r row) text(col string) string {
	return textFix.Replace(r.cols[col].text)
}

var textFix = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\x00", "")

func (r row) time(col string, loc *time.Location) (time.Time, error) {
	t, err := time.ParseInLocation(time.DateTime, r.cols[col].text, loc)
	if err != nil || t.Year() < 1970 {
		return time.Time{}, r.damaged(col)
	}
	return t, nil
}

var quote = regexp.MustCompile(`>>([0-9]{1,18})`)

func refs(body string) []int64 {
	var out []int64
	seen := map[int64]bool{}
	for _, m := range quote.FindAllStringSubmatch(body, -1) {
		if n, _ := strconv.ParseInt(m[1], 10, 64); n > 0 && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}

// Read parses a dump completely before returning anything.
func Read(r io.Reader, opt Options) (*Data, error) {
	loc := opt.Location
	if loc == nil {
		loc = Prague()
	}
	data := &Data{}
	var posts []*oldPost
	ids := map[string]map[int64]bool{"boardcategories": {}, "boards": {}, "users": {}, "posts": {}}

	d, err := readDump(r, func(r row) error {
		id, ok, err := r.number("id")
		if err != nil {
			return err
		}
		if !ok || id == 0 {
			return r.damaged("id")
		}
		if ids[r.table][id] {
			return newError("duplicate", r.line, r.table, id)
		}
		ids[r.table][id] = true
		switch r.table {
		case "boardcategories":
			data.Categories = append(data.Categories, Category{OldID: id, Name: r.text("categoryname")})
		case "boards":
			b := Board{OldID: id, OldSlug: r.text("shortname"), Name: r.text("longname")}
			if b.category, _, err = r.number("categoryid"); err != nil {
				return err
			}
			data.Boards = append(data.Boards, b)
		case "users":
			return data.addUser(r, id)
		case "posts":
			p := &oldPost{row: r, id: id}
			if p.board, _, err = r.number("boardid"); err != nil {
				return err
			}
			if p.user, p.hasUser, err = r.number("userid"); err != nil {
				return err
			}
			if p.parent, p.hasParent, err = r.number("parentid"); err != nil {
				return err
			}
			posts = append(posts, p)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	sort.Slice(data.Categories, func(i, j int) bool { return data.Categories[i].OldID < data.Categories[j].OldID })
	sort.Slice(data.Boards, func(i, j int) bool { return data.Boards[i].OldID < data.Boards[j].OldID })
	sort.Slice(data.Users, func(i, j int) bool { return data.Users[i].OldID < data.Users[j].OldID })
	sort.Slice(posts, func(i, j int) bool { return posts[i].id < posts[j].id })
	for i := range data.Categories {
		data.Categories[i].Position = i
	}
	data.fixBoards(ids["boardcategories"], opt.Lang)
	data.NextPost, data.noEnd = d.next, d.noEnd
	if err := data.addPosts(posts, ids, loc); err != nil {
		return nil, err
	}
	return data, nil
}

func (d *Data) addUser(r row, id int64) error {
	u := User{OldID: id, Name: r.text("username"), Bio: r.text("bio"), Role: RoleUser, Avatar: r.text("pfpfilename")}
	u.oldName = u.Name
	if u.Name == "" {
		return r.damaged("username")
	}
	role, _, err := r.number("role")
	if err != nil {
		return err
	}
	switch role {
	case adminRole:
		u.Role = RoleAdmin
	case 1:
	default:
		d.oddRoles = append(d.oddRoles, u.label())
	}
	if u.Banned, err = r.flag("is_banned"); err != nil {
		return err
	}
	if u.PostAnon, err = r.flag("postasanon"); err != nil {
		return err
	}
	d.Users = append(d.Users, u)
	return nil
}

// label is how reports call a user. Some people sign up with their e-mail as
// the name; reports then use the old number.
func (u User) label() string {
	if strings.Contains(u.oldName, "@") {
		return u.number()
	}
	return printable(u.oldName)
}

func (u User) number() string { return "#" + strconv.FormatInt(u.OldID, 10) }

func (u User) choice(m map[string]string) (string, bool) {
	if s, ok := m[u.oldName]; ok {
		return s, true
	}
	s, ok := m[u.number()]
	return s, ok
}

func (d *Data) fixBoards(categories map[int64]bool, lang string) {
	taken := map[string]bool{}
	for _, b := range d.Boards {
		if b.OldSlug == slug(b.OldSlug) {
			taken[b.OldSlug] = true
		}
	}
	rest := false
	used := map[string]bool{}
	for i := range d.Boards {
		b := &d.Boards[i]
		if b.Slug = slug(b.OldSlug); b.Slug != b.OldSlug || used[b.Slug] {
			base := b.Slug
			if base == "" {
				base = "board"
			}
			b.Slug = base
			for n := 2; taken[b.Slug] || used[b.Slug]; n++ {
				s := strconv.Itoa(n)
				b.Slug = base[:min(len(base), 12-len(s))] + s
			}
		}
		used[b.Slug] = true
		if !categories[b.category] {
			b.category, rest = 0, true
		}
	}
	if rest {
		d.Categories = append(d.Categories, Category{Name: tr(lang, "category"), Position: len(d.Categories)})
	}
}

var plain = strings.NewReplacer("á", "a", "ä", "a", "č", "c", "ď", "d", "é", "e", "ě", "e", "ë", "e", "í", "i", "ľ", "l", "ĺ", "l",
	"ň", "n", "ó", "o", "ô", "o", "ö", "o", "ř", "r", "ŕ", "r", "š", "s", "ť", "t", "ú", "u", "ů", "u", "ü", "u", "ý", "y", "ž", "z")

func slug(s string) string {
	s = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, plain.Replace(strings.ToLower(s)))
	return s[:min(len(s), 12)]
}

func (d *Data) addPosts(posts []*oldPost, ids map[string]map[int64]bool, loc *time.Location) error {
	byID := make(map[int64]*oldPost, len(posts))
	for _, p := range posts {
		byID[p.id] = p
	}
	// BORD accepted a reply to a reply, so walk up to the first post.
	root := func(p *oldPost) (*oldPost, bool) {
		seen := map[int64]bool{}
		for depth := 0; ; depth++ {
			if !p.hasParent {
				return p, depth > 1
			}
			if seen[p.id] {
				return nil, false
			}
			seen[p.id] = true
			if p = byID[p.parent]; p == nil {
				return nil, false
			}
		}
	}
	users := map[int64]*User{}
	for i := range d.Users {
		users[d.Users[i].OldID] = &d.Users[i]
	}
	last := map[int64]time.Time{}
	var tops []*oldPost
	for _, p := range posts {
		d.NextPost = max(d.NextPost, p.id+1)
		created, err := p.time("timestamp", loc)
		if err != nil {
			return err
		}
		top, nested := root(p)
		if top == nil || !ids["boards"][top.board] {
			d.orphans = append(d.orphans, p.id)
			continue
		}
		if nested {
			d.nested = append(d.nested, p.id)
		}
		if top == p {
			tops = append(tops, p)
		}
		if created.After(last[top.id]) {
			last[top.id] = created
		}
		n := Post{Number: p.id, Thread: top.id, Body: p.text("content"), CreatedAt: created,
			File: p.text("attachment"), stamp: p.cols["timestamp"].text}
		n.Refs = refs(n.Body)
		if u := users[p.user]; p.hasUser && u != nil {
			n.user = p.user
			if u.CreatedAt.IsZero() || created.Before(u.CreatedAt) {
				u.CreatedAt = created
			}
		} else {
			n.Anonymous = true
			if p.hasUser {
				d.unknown = append(d.unknown, p.id)
			}
		}
		d.Posts = append(d.Posts, n)
	}
	for _, p := range tops {
		t := Thread{Number: p.id, board: p.board, BumpedAt: last[p.id]}
		t.CreatedAt, _ = p.time("timestamp", loc)
		if v, ok := p.cols["bumptimestamp"]; ok && !v.null {
			var err error
			if t.BumpedAt, err = p.time("bumptimestamp", loc); err != nil {
				return err
			}
		}
		d.Threads = append(d.Threads, t)
	}
	return nil
}
