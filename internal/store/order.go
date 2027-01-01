package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// An order is written as a list of items: "c1 b4 b2 c3" is the category 1 with
// the boards 4 and 2, followed by the empty category 3. Reactions are "r5 r2".

// BoardOrder is the order of what Categories returned.
func BoardOrder(cats []Category) []string {
	var out []string
	for _, c := range cats {
		out = append(out, "c"+number(c.ID))
		for _, b := range c.Boards {
			out = append(out, "b"+number(b.ID))
		}
	}
	return out
}

// ReactionOrder leaves out the retired ones, which nobody can choose any more.
func ReactionOrder(list []Reaction) []string {
	var out []string
	for _, r := range list {
		if !r.Retired {
			out = append(out, "r"+number(r.ID))
		}
	}
	return out
}

func isCategory(item string) bool { return strings.HasPrefix(item, "c") }

// block is the item, with its boards when it is a category: order[from:to].
func block(order []string, item string) (from, to int) {
	from = slices.Index(order, item)
	if from < 0 {
		return 0, 0
	}
	for to = from + 1; isCategory(item) && to < len(order) && !isCategory(order[to]); to++ {
	}
	return from, to
}

// Shift moves an item by one place. A board at the edge of its category goes to
// the next one. The result is the same order when there is nowhere to go.
func Shift(order []string, item string, down bool) []string {
	out := slices.Clone(order)
	from, to := block(out, item)
	if from == to {
		return out
	}
	moved, at := slices.Clone(out[from:to]), from
	out = slices.Delete(out, from, to)
	switch {
	case isCategory(item) && down:
		if from == len(out) {
			return order
		}
		_, at = block(out, out[from])
	case isCategory(item):
		if from == 0 {
			return order
		}
		for at--; !isCategory(out[at]); at-- {
		}
	case down:
		at++ // behind the next board or behind the next heading
	default:
		at--
	}
	// The first line is always a heading when there are any.
	if at < 0 || at > len(out) || at == 0 && len(out) > 0 && isCategory(out[0]) && !isCategory(item) {
		return order
	}
	return slices.Insert(out, at, moved...)
}

// findMoved returns the one item whose move makes was into is, or "". Two
// neighbours that changed places could be either, so the hint goes first.
func findMoved(was, is []string, hint string) string {
	for _, item := range append([]string{hint}, was...) {
		a, b := block(was, item)
		c, d := block(is, item)
		if a == b || !slices.Equal(was[a:b], is[c:d]) {
			continue
		}
		if slices.Equal(slices.Delete(slices.Clone(was), a, b), slices.Delete(slices.Clone(is), c, d)) {
			return item
		}
	}
	return ""
}

// checkOrder compares the order somebody saw with the present one and makes
// sure that the new one has the same items.
func checkOrder(now, was, order []string) error {
	if !slices.Equal(now, was) {
		return ErrStale
	}
	if !slices.Equal(slices.Sorted(slices.Values(now)), slices.Sorted(slices.Values(order))) ||
		len(order) > 0 && !isCategory(order[0]) && slices.ContainsFunc(order, isCategory) {
		return ErrOrder
	}
	return nil
}

func itemID(item string) int64 {
	id, _ := strconv.ParseInt(item[1:], 10, 64)
	return id
}

// ArrangeBoards changes the order of boards and categories from was to order.
// moved is the item somebody moved, for the log. Nothing changes with ErrStale
// when the order is no longer was, and with ErrOrder when something is missing.
func (s *Store) ArrangeBoards(ctx context.Context, was, order []string, moved string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		cats, err := categories(ctx, tx)
		if err != nil {
			return err
		}
		if err := checkOrder(BoardOrder(cats), was, order); err != nil || slices.Equal(was, order) {
			return err
		}
		var category int64
		nc, nb := 0, 0
		for _, item := range order {
			id := itemID(item)
			if isCategory(item) {
				category, nb = id, 0
				_, err = tx.ExecContext(ctx, "UPDATE categories SET position = ? WHERE id = ?", nc, id)
				nc++
			} else {
				_, err = tx.ExecContext(ctx, "UPDATE boards SET category_id = ?, position = ? WHERE id = ?", category, nb, id)
				nb++
			}
			if err != nil {
				return err
			}
		}
		now, err := categories(ctx, tx)
		if err != nil {
			return err
		}
		moved = findMoved(was, order, moved)
		act, about, from := placeOf(cats, moved)
		_, _, to := placeOf(now, moved)
		return s.record(ctx, tx, act, about, moving(from, to), time.Time{})
	})
}

// place is where something is in the log: the third, or in a category.
type place struct {
	in string
	n  int
}

func moving(from, to place) string {
	switch {
	case from == to:
		return ""
	case from.in != to.in:
		return from.in + " → " + to.in
	case from.in != "":
		return fmt.Sprintf("%s: %d. → %d.", from.in, from.n, to.n)
	}
	return fmt.Sprintf("%d. → %d.", from.n, to.n)
}

func placeOf(cats []Category, item string) (a Action, about string, at place) {
	for i, c := range cats {
		if item == "c"+number(c.ID) {
			return ActCategoryMove, c.Name, place{"", i + 1}
		}
		for j, b := range c.Boards {
			if item == "b"+number(b.ID) {
				return ActBoardMove, slashed(b.Slug), place{c.Name, j + 1}
			}
		}
	}
	return ActBoardMove, "", place{}
}

// ArrangeReactions is ArrangeBoards for reactions. The retired ones keep their
// places among the others, which decide the order under old posts.
func (s *Store) ArrangeReactions(ctx context.Context, was, order []string, moved string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		list, err := reactions(ctx, tx)
		if err != nil {
			return err
		}
		if err := checkOrder(ReactionOrder(list), was, order); err != nil || slices.Equal(was, order) {
			return err
		}
		names := map[int64]string{}
		for _, r := range list {
			names[r.ID] = r.Name
		}
		slices.SortFunc(list, func(a, b Reaction) int {
			if a.Position != b.Position {
				return a.Position - b.Position
			}
			return int(a.ID - b.ID)
		})
		next := 0
		for i, r := range list {
			id := r.ID
			if !r.Retired {
				id = itemID(order[next])
				next++
			}
			if _, err := tx.ExecContext(ctx, "UPDATE reactions SET position = ? WHERE id = ?", i, id); err != nil {
				return err
			}
		}
		if moved = findMoved(was, order, moved); moved == "" {
			return s.record(ctx, tx, ActReactionMove, "", "", time.Time{})
		}
		from, to := place{n: slices.Index(was, moved) + 1}, place{n: slices.Index(order, moved) + 1}
		return s.record(ctx, tx, ActReactionMove, ":"+names[itemID(moved)]+":", moving(from, to), time.Time{})
	})
}

// spread gives the boards of a category different positions. Boards from an
// import share one and are sorted by address, so a new address would move them.
func spread(ctx context.Context, tx *sql.Tx, category int64) error {
	_, err := tx.ExecContext(ctx, `UPDATE boards SET position = n.place FROM (
		SELECT id, row_number() OVER (ORDER BY position, slug) - 1 AS place FROM boards WHERE category_id = ?) n WHERE n.id = boards.id`, category)
	return err
}
