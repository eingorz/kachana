package feed

import (
	"cmp"
	"context"
	"encoding/base64"
	"math/rand/v2"
	"slices"
	"testing"
)

var ctx = context.Background()

type post struct {
	Item
	deleted bool
	seen    int64 // 0 is unseen
}

// memory is a straightforward Source and the reference for SQL.
type memory struct {
	posts []post // by number
	marks int64
}

func (m *memory) add(thread int64) int64 {
	n := int64(len(m.posts) + 1)
	if thread == 0 {
		thread = n
	}
	m.posts = append(m.posts, post{Item: Item{n, thread}})
	return n
}

func (m *memory) mark(items ...Item) {
	for _, it := range items {
		if p := &m.posts[it.Post-1]; p.seen == 0 {
			m.marks++
			p.seen = m.marks
		}
	}
}

// shown is what the constant of that name in sql.go says.
func (p post) shown() bool { return !p.deleted && p.Post == p.Thread }

func (m *memory) visible() (n int) {
	for _, p := range m.posts {
		if p.shown() {
			n++
		}
	}
	return n
}

func (m *memory) Newest(context.Context) (int64, error) { return int64(len(m.posts)), nil }

func (m *memory) Open(_ context.Context, user int64) (View, error) {
	v := View{User: user, Newest: int64(len(m.posts)), Seen: m.marks}
	skip := min(maxNew, (m.visible()+2)/3)
	for _, p := range slices.Backward(m.posts) {
		if !p.shown() {
			continue
		}
		if skip == 0 {
			v.Floor = p.Post
			break
		}
		skip--
	}
	return v, nil
}

// last maps threads with a post above the floor to the newest such post.
func (m *memory) last(v View) map[int64]int64 {
	last := map[int64]int64{}
	for _, p := range m.posts[v.Floor:v.Newest] {
		last[p.Thread] = p.Post
	}
	return last
}

func (m *memory) list(v View, seen bool, limit int, rank func(Item) (int64, bool)) (out []Item) {
	var found []ranked
	for _, p := range m.posts[:v.Newest] {
		if k, ok := rank(p.Item); ok && p.shown() && (p.seen > 0 && p.seen <= v.Seen) == seen {
			found = append(found, ranked{p.Item, k})
		}
	}
	slices.SortFunc(found, func(a, b ranked) int { return cmp.Compare(a.rank, b.rank) })
	for _, f := range found[:min(limit, len(found))] {
		out = append(out, f.Item)
	}
	return out
}

func (m *memory) New(_ context.Context, v View, below int64, limit int) ([]Item, error) {
	return m.list(v, false, limit, func(it Item) (int64, bool) { return -it.Post, it.Post > v.Floor && it.Post < below }), nil
}

func (m *memory) Active(_ context.Context, v View, below int64, limit int) (out []Active, _ error) {
	threads := m.last(v)
	for _, it := range m.list(v, false, limit, func(it Item) (int64, bool) {
		last := threads[it.Thread]
		return -last, it.Post == it.Thread && it.Post <= v.Floor && last > 0 && last < below
	}) {
		out = append(out, Active{it, threads[it.Thread]})
	}
	return out, nil
}

func (m *memory) Older(_ context.Context, v View, from, to int64, limit int) ([]Item, error) {
	threads := m.last(v)
	return m.list(v, false, limit, func(it Item) (int64, bool) {
		k := Key(it.Post)
		return k, k >= from && k < to && it.Post <= v.Floor && (it.Post != it.Thread || threads[it.Thread] == 0)
	}), nil
}

func (m *memory) Seen(_ context.Context, v View, from, to int64, limit int) ([]Item, error) {
	return m.list(v, true, limit, func(it Item) (int64, bool) {
		k := Key(it.Post)
		return k, k >= from && k < to
	}), nil
}

// random makes n posts, about a sixth of them opening a thread. Threads are of
// uneven size, some posts are seen and some deleted.
func random(r *rand.Rand, n int, seen, deleted float64) *memory {
	m := &memory{}
	for range n {
		thread := int64(0)
		if len(m.posts) > 0 && r.IntN(6) > 0 {
			thread = m.posts[len(m.posts)-1-min(r.IntN(len(m.posts)), r.IntN(len(m.posts)))].Thread
		}
		m.add(thread)
	}
	for _, i := range r.Perm(n) {
		if r.Float64() < seen {
			m.mark(m.posts[i].Item)
		}
		m.posts[i].deleted = r.Float64() < deleted
	}
	return m
}

func get(t testing.TB, src Source, cursor string, seed uint64, limit int) Page {
	t.Helper()
	p, err := Get(ctx, src, 1, cursor, seed, limit)
	if err != nil {
		t.Fatal(err)
	}
	if p.Next == "" || len(p.Items) > limit {
		t.Fatalf("bad page %+v", p)
	}
	for _, it := range p.Items {
		if it.Post != it.Thread {
			t.Fatalf("reply %d from thread %d in the feed", it.Post, it.Thread)
		}
	}
	return p
}

// scroll reads until it has n items.
func scroll(t testing.TB, src Source, seed uint64, limit, n int) (out []Item) {
	t.Helper()
	cursor := ""
	for len(out) < n {
		p := get(t, src, cursor, seed, limit)
		if len(p.Items) == 0 {
			t.Fatalf("the feed ended after %d items", len(out))
		}
		out = append(out, p.Items...)
		cursor = p.Next
	}
	return out[:n]
}

func TestEmptyThenFirstPost(t *testing.T) {
	t.Parallel()
	m := &memory{}
	p := get(t, m, "", 1, 10)
	for range 3 {
		if p = get(t, m, p.Next, 1, 10); len(p.Items) != 0 {
			t.Fatal("items from nowhere")
		}
	}
	m.add(0)
	if p = get(t, m, p.Next, 1, 10); len(p.Items) != 1 {
		t.Fatalf("the first post did not show up: %+v", p)
	}
}

func TestOnePostForever(t *testing.T) {
	t.Parallel()
	for _, seen := range []float64{0, 1} {
		m := random(rand.New(rand.NewPCG(1, 1)), 1, seen, 0)
		cursor := ""
		for i := range 100 {
			p := get(t, m, cursor, 1, 10)
			if len(p.Items) != 1 {
				t.Fatalf("page %d has %d items", i, len(p.Items))
			}
			m.mark(p.Items...)
			cursor = p.Next
		}
	}
}

// A pass is a permutation of all visible posts, unseen ones first, and the
// next passes keep the distance between two showings of one post.
func TestPasses(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(2, 2))
	for _, n := range []int{2, 8, 20, 60, 250, 1500} {
		for _, seen := range []float64{0, 0.5, 1} {
			for range 5 {
				m := random(r, n, seen, 0.1)
				total := m.visible()
				if total < 2 {
					continue
				}
				got := scroll(t, m, r.Uint64(), 1+r.IntN(MaxLimit), 4*total)
				shown := map[int64]int{}
				old := false
				for i, it := range got {
					if m.posts[it.Post-1].deleted {
						t.Fatal("deleted post shown")
					}
					if at, ok := shown[it.Post]; ok != (i >= total) || ok && i-at < min(total-1, max(total-2*lookahead, Gap)) {
						t.Fatalf("n=%d: post %d at %d and %d", total, it.Post, at, i)
					}
					shown[it.Post] = i
					if i < total {
						if s := m.posts[it.Post-1].seen > 0; old && !s {
							t.Fatal("unseen post after a seen one")
						} else {
							old = s
						}
					}
				}
			}
		}
	}
}

// Posts added, seen and deleted while scrolling neither repeat nor hide others.
func TestChangesWhileScrolling(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(3, 3))
	for range 60 {
		m := random(r, 2+r.IntN(1200), r.Float64(), 0.05)
		at := len(m.posts)
		start := slices.Clone(m.posts)
		shown := map[int64]bool{}
		cursor := ""
		for done := false; !done; {
			p := get(t, m, cursor, 7, 1+r.IntN(20))
			for _, it := range p.Items {
				if it.Post > int64(at) || shown[it.Post] {
					done = true // the next pass
					break
				}
				shown[it.Post] = true
			}
			cursor = p.Next
			if r.IntN(2) == 0 {
				m.mark(p.Items...)
			}
			for range r.IntN(5) {
				m.add(m.posts[r.IntN(len(m.posts))].Thread * int64(r.IntN(2)))
			}
			if r.IntN(3) == 0 {
				m.posts[r.IntN(len(m.posts))].deleted = true
			}
		}
		for _, p := range start {
			if p.shown() && !m.posts[p.Post-1].deleted && !shown[p.Post] {
				t.Fatalf("post %d of %d skipped", p.Post, at)
			}
		}
		for _, p := range m.posts[at:] {
			if p.shown() && !slices.Contains(scroll(t, m, 7, 50, m.visible()), p.Item) {
				t.Fatalf("new post %d never shown", p.Post)
			}
		}
	}
}

func TestPageSizeDoesNotMatter(t *testing.T) {
	t.Parallel()
	m := random(rand.New(rand.NewPCG(4, 4)), 2000, 0.3, 0.1)
	want := scroll(t, m, 9, 1, 1500)
	for _, limit := range []int{3, 10, 50} {
		if !slices.Equal(want, scroll(t, m, 9, limit, 1500)) {
			t.Errorf("limit %d changes the order", limit)
		}
	}
	if slices.Equal(want, scroll(t, m, 10, 1, 1500)) {
		t.Error("the seed does nothing")
	}
}

// Hundreds of new posts in one thread must not take over the feed.
func TestFlood(t *testing.T) {
	t.Parallel()
	m := &memory{}
	for i := range 1500 {
		m.add(int64(i - i%5 + 1))
	}
	for range 280 {
		m.add(1)
	}
	got := scroll(t, m, 5, 10, 900) // three passes
	for i, it := range got {
		for _, before := range got[max(0, i-Gap):i] {
			if before.Thread == it.Thread {
				t.Fatalf("thread %d repeats before slot %d", it.Thread, i)
			}
		}
	}
	for pass := range 3 {
		n := 0
		for _, it := range got[300*pass : 300*(pass+1)] {
			if it.Thread == 1 {
				n++
			}
		}
		if n != 1 {
			t.Errorf("pass %d shows the flooded thread %d times", pass, n)
		}
	}
	// With two threads the best possible is taking turns.
	m = &memory{}
	for i := range 40 {
		m.add(int64(1 + i%2))
	}
	for i, it := range scroll(t, m, 5, 10, 30) {
		if i > 0 && it.Thread == got[0].Thread {
			t.Fatalf("no turns at slot %d", i)
		}
		got[0] = it
	}
}

func TestMix(t *testing.T) {
	t.Parallel()
	m := random(rand.New(rand.NewPCG(6, 6)), 5000, 0, 0)
	v, _ := m.Open(ctx, 1)
	threads := m.last(v)
	var fresh, active, older int
	for _, it := range scroll(t, m, 6, 20, 100) {
		switch {
		case it.Post > v.Floor:
			fresh++
		case it.Post == it.Thread && threads[it.Thread] > 0:
			active++
		default:
			older++
		}
	}
	if fresh < 35 || active < 8 || older < 15 {
		t.Errorf("new %d, active %d, older %d", fresh, active, older)
	}
}

// Whoever still holds a cursor from the feed with replies gets a new feed.
func TestOldCursor(t *testing.T) {
	t.Parallel()
	m := random(rand.New(rand.NewPCG(7, 7)), 100, 0.4, 0.1)
	b, err := base64.RawURLEncoding.DecodeString(get(t, m, "", 7, 9).Next)
	if err != nil {
		t.Fatal(err)
	}
	b[0] = 1
	if _, err := Get(ctx, m, 1, base64.RawURLEncoding.EncodeToString(b), 7, 9); err != ErrCursor {
		t.Errorf("%v", err)
	}
}

func FuzzCursor(f *testing.F) {
	m := random(rand.New(rand.NewPCG(8, 8)), 300, 0.4, 0.1)
	cursor := ""
	for range 12 {
		p := get(f, m, cursor, 8, 9)
		cursor = p.Next
		f.Add(cursor)
	}
	f.Add("")
	f.Fuzz(func(t *testing.T, s string) {
		st, err := decode(s)
		if err != nil {
			return
		}
		st.Newest = min(st.Newest, int64(len(m.posts))) // SQL does not index by it
		st.Floor = min(st.Floor, st.Newest)
		p := get(t, m, st.encode(), 1, 10)
		if len(p.Items) == 0 {
			t.Fatal("the feed ended")
		}
		get(t, m, p.Next, 1, 10)
	})
}
