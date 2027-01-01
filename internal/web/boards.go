package web

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/eingorz/kachana/internal/fold"
	"github.com/eingorz/kachana/internal/store"
)

// The administration of boards. sort.js makes it nicer: it sends the same forms
// and puts the list from the answer into the page.

// mover is what the handle of an item and the buttons used without scripts
// need to know.
type mover struct {
	Item, Name  string // such as b5, see store.BoardOrder
	First, Last bool
}

type boardRow struct {
	store.Board
	Mover mover
	Form  *boardForm
}

func (b boardRow) Empty() bool { return b.Threads+b.Archived == 0 }

type categoryRow struct {
	store.Category
	Mover mover
	Rows  []boardRow
	New   *boardForm
}

// boardForm is the form of a board. Field is the one that did not pass, if any.
type boardForm struct {
	store.Board
	Limit string // as it was written
	Field string
	Error string
}

const defaultThreadLimit = 100

func (q *request) boardsPage(form *boardForm, formErr error) error {
	cats, err := q.s.store.Categories(q.Context())
	if err != nil {
		return err
	}
	rows := make([]categoryRow, len(cats))
	for i, c := range cats {
		r := categoryRow{Category: c, New: &boardForm{Limit: strconv.Itoa(defaultThreadLimit)}, Mover: mover{"c" + strconv.FormatInt(c.ID, 10), c.Name, i == 0, i == len(cats)-1}}
		for j, b := range c.Boards {
			row := boardRow{Board: b, Form: &boardForm{Board: b, Limit: strconv.Itoa(b.ThreadLimit)}, Mover: mover{"b" + strconv.FormatInt(b.ID, 10), b.Name, i == 0 && j == 0, i == len(cats)-1 && j == len(c.Boards)-1}}
			if form != nil && form.ID == b.ID {
				row.Form = form
			}
			r.Rows = append(r.Rows, row)
		}
		if form != nil && form.ID == 0 && form.CategoryID == c.ID {
			r.New = form
		}
		rows[i] = r
	}
	status := formStatus(formErr)
	var fe formError
	if form != nil && errors.As(formErr, &fe) {
		form.Error, formErr = q.T(fe.key, fe.args...), nil // shown in the form
	}
	return q.renderErr(status, "boards", q.T("boards.title"), struct {
		Categories []categoryRow
		Order      string
	}{rows, strings.Join(store.BoardOrder(cats), " ")}, formErr)
}

var errChanged = invalid("error.changed")

func formStatus(err error) int {
	var fe formError
	switch {
	case err == nil:
		return http.StatusOK
	case errors.As(err, &fe) && fe.key == "error.changed":
		return http.StatusConflict
	}
	return http.StatusUnprocessableEntity
}

func (s *Server) boardsList(q *request) error { return q.boardsPage(nil, nil) }

func (s *Server) saveCategory(q *request) error {
	id, _ := strconv.ParseInt(q.PostFormValue("id"), 10, 64)
	name, err := q.line("name", 40)
	if err != nil {
		return q.boardsPage(nil, err)
	}
	if id, err = s.store.SaveCategory(q.Context(), store.Category{ID: id, Name: name}); errors.Is(err, store.ErrNotFound) {
		return q.boardsPage(nil, errChanged)
	} else if err != nil {
		return err
	}
	return q.redirect("/admin/boards?ok=saved#c" + strconv.FormatInt(id, 10))
}

func cleanSlug(s string) string { return strings.ToLower(strings.Trim(s, "/ \r\n\t")) }

// slugFrom makes an address of a name. It may be empty. sort.js does the same.
func slugFrom(name string) string {
	s := strings.Map(func(r rune) rune {
		if 'a' <= r && r <= 'z' || '0' <= r && r <= '9' {
			return r
		}
		return -1
	}, fold.String(name))
	return s[:min(len(s), store.MaxSlug)]
}

// readBoard returns the form also when something in it is wrong.
func (q *request) readBoard() (*boardForm, error) {
	f := &boardForm{Limit: strings.TrimSpace(q.PostFormValue("thread_limit"))}
	f.Slug, f.Name = cleanSlug(q.PostFormValue("slug")), strings.TrimSpace(q.PostFormValue("name"))
	f.ID, _ = strconv.ParseInt(q.PostFormValue("id"), 10, 64)
	f.Description = strings.Join(strings.Fields(q.PostFormValue("description")), " ")
	f.CategoryID, _ = strconv.ParseInt(q.PostFormValue("category"), 10, 64)
	wrong := func(field string, err error) (*boardForm, error) {
		f.Field = field
		return f, err
	}
	name, err := q.line("name", 60)
	if err != nil {
		return wrong("name", err)
	}
	f.Name = name
	if f.ID == 0 && f.Slug == "" {
		if f.Slug = slugFrom(f.Name); f.Slug == "" {
			return wrong("slug", invalid("error.slug_empty"))
		}
	}
	if !store.ValidSlug(f.Slug) {
		return wrong("slug", invalid("error.slug"))
	}
	if utf8.RuneCountInString(f.Description) > 200 {
		return wrong("description", invalid("error.too_long", 200))
	}
	if f.ThreadLimit, err = q.number("thread_limit", 1, maxThreadLimit); f.Limit == "" && f.ID == 0 {
		f.ThreadLimit = defaultThreadLimit
	} else if err != nil {
		return wrong("limit", err)
	}
	return f, nil
}

func (s *Server) saveBoard(q *request) error {
	f, err := q.readBoard()
	if err != nil {
		return q.boardsPage(f, err)
	}
	b := f.Board
	if b.ID != 0 && q.PostFormValue("category") == q.PostFormValue("category_was") {
		b.CategoryID = 0 // somebody else could have moved it meanwhile
	}
	id, err := s.store.SaveBoard(q.Context(), b)
	switch {
	case errors.Is(err, store.ErrNameTaken):
		f.Field = "slug"
		return q.boardsPage(f, invalid("error.slug_taken", "/"+f.Slug+"/"))
	case errors.Is(err, store.ErrNotFound):
		return q.boardsPage(nil, errChanged)
	case err != nil:
		return err
	}
	return q.redirect("/admin/boards?ok=saved#b" + strconv.FormatInt(id, 10))
}

func (q *request) deleted(err error) error {
	if errors.Is(err, store.ErrNotEmpty) {
		return q.boardsPage(nil, invalid("error.not_empty"))
	}
	if errors.Is(err, store.ErrNotFound) {
		return q.boardsPage(nil, errChanged)
	}
	if err != nil {
		return err
	}
	return q.redirect("/admin/boards?ok=deleted")
}

func (s *Server) deleteBoard(q *request) error {
	id, err := q.id("id")
	if err != nil {
		return err
	}
	return q.deleted(s.store.DeleteBoard(q.Context(), id))
}

func (s *Server) deleteCategory(q *request) error {
	id, err := q.id("id")
	if err != nil {
		return err
	}
	return q.deleted(s.store.DeleteCategory(q.Context(), id))
}

// Order. A script sends the whole order together with the one it began with,
// so that it never overwrites what another admin did. Without scripts a button
// moves one item by one place.

func (q *request) orders() (was, order []string, moved string) {
	return strings.Fields(q.PostFormValue("was")), strings.Fields(q.PostFormValue("order")), q.PostFormValue("moved")
}

// shifted reads the button that was pressed.
func (q *request) shifted(was []string) (order []string, item string) {
	item = q.PostFormValue("up")
	if down := q.PostFormValue("down"); down != "" {
		return store.Shift(was, down, true), down
	}
	return store.Shift(was, item, false), item
}

// arranged answers a change of the order.
func (q *request) arranged(err error, page, item string, show func(error) error) error {
	switch {
	case errors.Is(err, store.ErrStale):
		return show(errChanged)
	case errors.Is(err, store.ErrOrder):
		return show(invalid("error.order"))
	case err != nil:
		return err
	}
	to := page + "?ok=order"
	if item != "" && strings.Trim(item, "bcr0123456789") == "" {
		to += "#" + item
	}
	return q.redirect(to)
}

func (q *request) boardsArranged(err error, item string) error {
	return q.arranged(err, "/admin/boards", item, func(e error) error { return q.boardsPage(nil, e) })
}

func (s *Server) orderBoards(q *request) error {
	was, order, moved := q.orders()
	return q.boardsArranged(s.store.ArrangeBoards(q.Context(), was, order, moved), moved)
}

func (s *Server) moveBoard(q *request) error {
	cats, err := s.store.Categories(q.Context())
	if err != nil {
		return err
	}
	was := store.BoardOrder(cats)
	order, item := q.shifted(was)
	return q.boardsArranged(s.store.ArrangeBoards(q.Context(), was, order, item), item)
}

func (s *Server) orderReactions(q *request) error {
	was, order, moved := q.orders()
	return q.arranged(s.store.ArrangeReactions(q.Context(), was, order, moved), "/admin/reactions", moved, q.showReactions)
}

func (s *Server) moveReaction(q *request) error {
	list, err := s.store.Reactions(q.Context())
	if err != nil {
		return err
	}
	was := store.ReactionOrder(list)
	order, item := q.shifted(was)
	return q.arranged(s.store.ArrangeReactions(q.Context(), was, order, item), "/admin/reactions", item, q.showReactions)
}
