package bordimport

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Count splits the records of the dump. What is neither new nor here is left
// out, see Orphans and Gone.
type Count struct{ Total, New, Here int }

func (c *Count) add(here bool) {
	c.Total++
	if here {
		c.Here++
	} else {
		c.New++
	}
}

// Summary holds no passwords, e-mails or post texts.
type Summary struct {
	DryRun                                           bool
	Categories, Boards, Users, Threads, Posts, Files Count
	Admins, Banned, Anonymous, Quotes, DeadQuotes    int
	Orphans, Gone, Nested, UnknownAuthor             []int64
	NameCollisions                                   []string
	PostCollisions                                   []int64
	OddRoles                                         []string
	OddNames                                         []int64 // user IDs in BORD
	ChangedSlugs, MergedBoards                       []string
	NoUploads                                        bool
	NoEndMark                                        bool     // cannot tell whether the dump is complete
	Missing, Refused                                 []string // file names
	Filled                                           int
}

// Blocked reports whether a real import would refuse to run.
func (s *Summary) Blocked() bool { return len(s.NameCollisions)+len(s.PostCollisions) > 0 }

func newSummary(d *Data, opt Options) *Summary {
	s := &Summary{DryRun: opt.DryRun, NoUploads: opt.Uploads == "", NoEndMark: d.noEnd,
		Orphans: d.orphans, Nested: d.nested, UnknownAuthor: d.unknown, OddRoles: d.oddRoles}
	s.Posts.Total = len(d.orphans)
	for _, u := range d.Users {
		if u.Role == RoleAdmin {
			s.Admins++
		}
		if u.Banned {
			s.Banned++
		}
	}
	for _, b := range d.Boards {
		if b.Slug != b.OldSlug {
			s.ChangedSlugs = append(s.ChangedSlugs, "/"+printable(b.OldSlug)+"/ → /"+b.Slug+"/")
		}
	}
	numbers := map[int64]bool{}
	for _, p := range d.Posts {
		numbers[p.Number] = true
	}
	for _, p := range d.Posts {
		if p.Anonymous {
			s.Anonymous++
		}
		for _, r := range p.Refs {
			if s.Quotes++; !numbers[r] {
				s.DeadQuotes++
			}
		}
	}
	return s
}

const maxListed = 20

func list(items []string, lang string) string {
	if len(items) <= maxListed {
		return strings.Join(items, ", ")
	}
	return strings.Join(items[:maxListed], ", ") + " " + tr(lang, "s.more", len(items)-maxListed)
}

func numbers(ids []int64, lang string) string {
	s := make([]string, len(ids))
	for i, id := range ids {
		s[i] = strconv.FormatInt(id, 10)
	}
	return list(s, lang)
}

// Text is the report for the terminal or the setup page, as plain text.
func (s *Summary) Text(lang string) string {
	var b strings.Builder
	line := func(key string, args ...any) { b.WriteString(tr(lang, key, args...) + "\n") }
	counted := func(key, items string, n int) {
		if n > 0 {
			line(key, fmt.Sprintf("%d (%s)", n, items))
		}
	}
	if s.DryRun {
		line("s.dry")
	} else {
		line("s.done")
	}
	b.WriteString("\n")
	const width = 24
	cell := func(name string) {
		b.WriteString(name + strings.Repeat(" ", max(1, width-utf8.RuneCountInString(name))))
	}
	cell("")
	line("s.head")
	for _, r := range []struct {
		key string
		c   Count
	}{{"s.categories", s.Categories}, {"s.boards", s.Boards}, {"s.users", s.Users}, {"s.threads", s.Threads}, {"s.posts", s.Posts}, {"s.files", s.Files}} {
		cell(tr(lang, r.key))
		fmt.Fprintf(&b, "%d / %d / %d\n", r.c.Total, r.c.New, r.c.Here)
	}
	b.WriteString("\n")
	if s.NoEndMark {
		line("s.noend")
	}
	line("s.people", s.Admins, s.Banned, s.Anonymous)
	line("s.quotes", s.Quotes, s.DeadQuotes)
	counted("s.collisions", list(s.NameCollisions, lang), len(s.NameCollisions))
	counted("s.postclash", numbers(s.PostCollisions, lang), len(s.PostCollisions))
	counted("s.orphans", numbers(s.Orphans, lang), len(s.Orphans))
	counted("s.gone", numbers(s.Gone, lang), len(s.Gone))
	counted("s.nested", numbers(s.Nested, lang), len(s.Nested))
	counted("s.unknown", numbers(s.UnknownAuthor, lang), len(s.UnknownAuthor))
	counted("s.roles", list(s.OddRoles, lang), len(s.OddRoles))
	counted("s.names", numbers(s.OddNames, lang), len(s.OddNames))
	counted("s.slugs", list(s.ChangedSlugs, lang), len(s.ChangedSlugs))
	counted("s.merged", list(s.MergedBoards, lang), len(s.MergedBoards))
	if s.NoUploads {
		line("s.nouploads")
	}
	counted("s.missing", list(s.Missing, lang), len(s.Missing))
	counted("s.refused", list(s.Refused, lang), len(s.Refused))
	if s.Filled > 0 {
		line("s.filled", s.Filled)
	}
	line("s.passwords")
	return b.String()
}
