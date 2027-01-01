package store

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestShift(t *testing.T) {
	const order = "c1 b1 b2 c2 c3 b3"
	for _, c := range []struct{ item, up, down string }{
		{"b1", order, "c1 b2 b1 c2 c3 b3"},
		{"b2", "c1 b2 b1 c2 c3 b3", "c1 b1 c2 b2 c3 b3"},
		{"b3", "c1 b1 b2 c2 b3 c3", order},
		{"c1", order, "c2 c1 b1 b2 c3 b3"},
		{"c2", "c2 c1 b1 b2 c3 b3", "c1 b1 b2 c3 b3 c2"},
		{"c3", "c1 b1 b2 c3 b3 c2", order},
		{"b9", order, order},
		{"", order, order},
	} {
		was := strings.Fields(order)
		if got := strings.Join(Shift(was, c.item, false), " "); got != c.up {
			t.Errorf("%s up: %s", c.item, got)
		}
		if got := strings.Join(Shift(was, c.item, true), " "); got != c.down {
			t.Errorf("%s down: %s", c.item, got)
		}
		if strings.Join(was, " ") != order {
			t.Fatalf("%s changed its argument: %s", c.item, was)
		}
	}
	if got := Shift([]string{"r1", "r2"}, "r2", false); !slices.Equal(got, []string{"r2", "r1"}) {
		t.Error(got)
	}
}

// Instances from before can have the same number everywhere.
func TestArrangeBoards(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.db.Exec(`INSERT INTO categories (id, name, position) VALUES (1, 'A', 5), (2, 'B', 5), (3, 'C', 0);
		INSERT INTO boards (id, slug, name, category_id, position) VALUES (1, 'x', 'X', 1, 0), (2, 'a', 'A', 1, 0), (3, 'm', 'M', 1, 0), (4, 'q', 'Q', 2, 7)`); err != nil {
		t.Fatal(err)
	}
	now := func() string {
		t.Helper()
		cats, err := s.Categories(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(BoardOrder(cats), " ")
	}
	const old = "c3 c1 b2 b3 b1 c2 b4"
	if got := now(); got != old {
		t.Fatal(got)
	}
	arrange := func(was, order string) error {
		return s.ArrangeBoards(ctx, strings.Fields(was), strings.Fields(order), "")
	}
	for _, c := range []struct {
		was, order string
		want       error
	}{
		{"c3 c1 b3 b2 b1 c2 b4", old, ErrStale},
		{"", old, ErrStale},
		{old, "", ErrOrder},
		{old, "c3 c1 b2 b3 b1 c2", ErrOrder},
		{old, old + " b4", ErrOrder},
		{old, old + " b9", ErrOrder},
		{old, "c3 c1 b2 b3 b1 c2 b2", ErrOrder},
		{old, "b4 c3 c1 b2 b3 b1 c2", ErrOrder},
		{old, "c3 c1 b2 b3 b1 b4", ErrOrder},
		{old, "c3 c1 b2 b3 b1 c2 x", ErrOrder},
	} {
		if err := arrange(c.was, c.order); !errors.Is(err, c.want) {
			t.Errorf("%q: %v", c.order, err)
		}
		if got := now(); got != old {
			t.Fatalf("%q changed the order to %s", c.order, got)
		}
	}

	// A new address must not move a board among others with the same number.
	if _, err := s.SaveBoard(ctx, Board{ID: 2, Slug: "zz", Name: "A", ThreadLimit: 9}); err != nil {
		t.Fatal(err)
	}
	if got := now(); got != old {
		t.Errorf("a new address moved the board: %s", got)
	}
	const next = "c2 b4 c3 b1 c1 b2 b3"
	if err := arrange(old, next); err != nil || now() != next {
		t.Errorf("%s, %v", now(), err)
	}
	if id, err := s.SaveBoard(ctx, Board{Slug: "new", Name: "New", CategoryID: 2, ThreadLimit: 9}); err != nil || id != 5 {
		t.Error(id, err)
	}
	if _, err := s.SaveCategory(ctx, Category{Name: "D"}); err != nil {
		t.Error(err)
	}
	// Through the form without scripts a board goes to the end of the category.
	if _, err := s.SaveBoard(ctx, Board{ID: 3, Slug: "m", Name: "M", CategoryID: 2, ThreadLimit: 9}); err != nil {
		t.Error(err)
	}
	if got := now(); got != "c2 b4 b5 b3 c3 b1 c1 b2 c4" {
		t.Error(got)
	}
}

func TestArrangeReactionsKeepsRetired(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// 1, 2 (retired), 3, 4 ... some with the same number
	if _, err := s.db.Exec("UPDATE reactions SET position = 0 WHERE id < 5; UPDATE reactions SET retired = 1 WHERE id = 2"); err != nil {
		t.Fatal(err)
	}
	list, err := s.Reactions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	was := ReactionOrder(list)
	order := slices.Clone(was)
	order[0], order[1] = order[1], order[0]
	if err := s.ArrangeReactions(ctx, was, append(slices.Clone(order[1:]), "r2"), ""); !errors.Is(err, ErrOrder) {
		t.Error(err)
	}
	if err := s.ArrangeReactions(ctx, was, order, ""); err != nil {
		t.Fatal(err)
	}
	var ids string
	if err := s.db.QueryRow("SELECT group_concat(id, ' ') FROM (SELECT id FROM reactions ORDER BY position, id LIMIT 4)").Scan(&ids); err != nil || ids != "3 2 1 4" {
		t.Errorf("%s, %v", ids, err)
	}
}
