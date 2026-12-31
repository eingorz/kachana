package web

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/eingorz/kachana/internal/fold"
	"github.com/eingorz/kachana/internal/markup"
	"github.com/eingorz/kachana/internal/store"
)

const (
	maxSearch      = 100 // characters
	maxSearchWords = 6
	searchThreads  = 6
	searchPosts    = 6
	searchBoards   = 4
	searchRecent   = 4 // threads offered before anything is typed

	searchesPerMinute = 240 // one for nearly every key
)

// hit is a thread or a post that was found. It says nothing about authors.
type hit struct {
	Href  string
	Title string
	Note  string
	Board string
	File  *store.File
}

// command is something the palette can do besides opening a page of content.
type command struct {
	Key   string // the shortcut, empty when there is none
	Label string
	Note  string
	Href  string
	Anon  string // for the switch of the default identity: "anon" or "name"
}

type searchData struct {
	Query    string
	Next     string // where to return after a command that stays here
	Boards   []store.Board
	Threads  []hit
	Posts    []hit
	Commands []command
}

func (d searchData) Nothing() bool {
	return d.Query != "" && len(d.Boards)+len(d.Threads)+len(d.Posts) == 0
}

// commands lists what the viewer may do. board is where the viewer is, or "".
func (q *request) commands(board string) []command {
	add, note := "/new", ""
	if board != "" {
		add, note = "/new?board="+board, q.T("palette.in_board", "/"+board+"/")
	}
	anon := command{Key: "A", Label: q.T("palette.as_anon"), Note: q.T("palette.now", q.user.Name), Anon: "anon"}
	if q.user.PostAnon {
		anon.Label, anon.Note, anon.Anon = q.T("palette.as_name"), q.T("palette.now", q.T("form.anon")), "name"
	}
	out := []command{
		{Key: "N", Label: q.T("board.new_thread"), Note: note, Href: add},
		{Key: "G", Label: q.T("palette.feed"), Href: "/feed"},
		anon,
		{Label: q.T("nav.settings"), Href: "/settings"},
		{Label: q.T("nav.profile"), Href: "/u/" + q.user.Name},
		{Label: q.T("nav.boards"), Href: "/"},
		{Label: q.T("nav.rules"), Href: "/rules"},
	}
	if q.user.IsMod() {
		out = append(out, command{Label: q.T("nav.invites"), Note: q.T("palette.manage"), Href: "/mod/invites"},
			command{Label: q.T("nav.users"), Note: q.T("palette.manage"), Href: "/mod/users"})
	}
	if q.user.IsAdmin() {
		out = append(out, command{Label: q.T("nav.manage_boards"), Note: q.T("palette.manage"), Href: "/admin/boards"},
			command{Label: q.T("nav.reactions"), Note: q.T("palette.manage"), Href: "/admin/reactions"},
			command{Label: q.T("nav.instance"), Note: q.T("palette.manage"), Href: "/admin/instance"})
	}
	return out
}

func hasAll(text string, words []string) bool {
	text = fold.String(text)
	return !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(text, w) })
}

// threadTitle is the subject, or the start of the first post.
func threadTitle(q *request, t store.Thread) string {
	if t.Subject != "" {
		return t.Subject
	}
	if e := markup.Excerpt(t.OP.Body, 60); e != "" {
		return e
	}
	return q.T("thread.untitled", t.ID)
}

func (q *request) threadHit(t store.Thread, words []string) hit {
	h := hit{Href: "/t/" + strconv.FormatInt(t.ID, 10), Title: threadTitle(q, t), Board: t.BoardSlug, File: t.OP.File,
		Note: page{request: q}.N("count.replies", t.Replies)}
	if t.Archived {
		h.Note += ", " + q.T("thread.archived")
	}
	if len(words) > 0 && !hasAll(h.Title, words) {
		h.Note = fold.Around(t.OP.Body, words, 90)
	}
	return h
}

// search is both the page for browsers without scripts and, as a fragment,
// the content of the palette.
func (s *Server) search(q *request) error {
	query := strings.Join(strings.Fields(q.URL.Query().Get("q")), " ")
	if utf8.RuneCountInString(query) > maxSearch {
		query = string([]rune(query)[:maxSearch])
	}
	if !s.searching.Take(strconv.FormatInt(q.user.ID, 10), searchesPerMinute) {
		return httpError{http.StatusTooManyRequests, "error.search_limit"}
	}
	words := strings.Fields(fold.String(query))
	slices.Sort(words)
	words = slices.Compact(words)
	words = words[:min(len(words), maxSearchWords)]

	cats, err := s.store.Categories(q.Context())
	if err != nil {
		return err
	}
	board := ""
	d := searchData{Query: query, Next: safeNext(q.URL.Query().Get("next"))}
	for _, c := range cats {
		for _, b := range c.Boards {
			if b.Slug == q.URL.Query().Get("board") {
				board = b.Slug
			}
			if len(words) > 0 && len(d.Boards) < searchBoards && hasAll("/"+b.Slug+"/ "+b.Name, words) {
				d.Boards = append(d.Boards, b)
			}
		}
	}

	var threads []store.Thread
	if len(words) == 0 {
		threads, err = s.store.ActiveThreads(q.Context(), searchRecent)
	} else {
		threads, err = s.store.SearchThreads(q.Context(), words, searchThreads)
	}
	if err != nil {
		return err
	}
	for _, t := range threads {
		d.Threads = append(d.Threads, q.threadHit(t, words))
	}

	posts, err := s.store.SearchPosts(q.Context(), words, searchPosts)
	if err != nil {
		return err
	}
	// A number leads straight to the post.
	if id, err := strconv.ParseInt(strings.TrimLeft(query, "># "), 10, 64); err == nil && id > 0 {
		p, err := s.store.Post(q.Context(), id)
		if err == nil && !p.Deleted {
			posts = append([]store.Post{p}, slices.DeleteFunc(posts, func(o store.Post) bool { return o.ID == id })...)
		} else if err != nil && err != store.ErrNotFound {
			return err
		}
	}
	for _, p := range posts {
		t, err := s.store.Thread(q.Context(), p.ThreadID)
		if err != nil {
			return err
		}
		h := hit{Href: "/t/" + strconv.FormatInt(p.ThreadID, 10) + "#p" + strconv.FormatInt(p.ID, 10), Title: fold.Around(p.Body, words, 90),
			Board: t.BoardSlug, Note: threadTitle(q, t), File: p.File}
		if h.Title == "" {
			h.Title = ">>" + strconv.FormatInt(p.ID, 10)
		}
		if h.File == nil {
			h.File = t.OP.File
		}
		d.Posts = append(d.Posts, h)
	}

	// The commands that match, otherwise the three most common ones.
	all := q.commands(board)
	for _, c := range all {
		if hasAll(c.Label+" "+c.Note, words) {
			d.Commands = append(d.Commands, c)
		}
	}
	if len(d.Commands) == 0 {
		d.Commands = all[:3]
	}
	if q.Header.Get("X-Fragment") != "" {
		return q.renderPart(http.StatusOK, "results", d)
	}
	return q.render(http.StatusOK, "search", q.T("palette.title"), d)
}

// identity changes only whether posts are anonymous by default.
func (s *Server) identity(q *request) error {
	as := q.PostFormValue("as")
	if !oneOf(as, "anon", "name") {
		return errBadInput
	}
	u := q.user
	if err := s.store.SaveProfile(q.Context(), u.ID, store.Profile{Bio: u.Bio, Accent: u.Accent, Theme: u.Theme, Lang: u.Lang, PostAnon: as == "anon"}); err != nil {
		return err
	}
	if q.Header.Get("X-Fragment") != "" {
		q.w.WriteHeader(http.StatusNoContent)
		return nil
	}
	return q.redirect(safeNext(q.PostFormValue("next")))
}
