// Package feed decides the order of posts in the doomscroll.
//
// Which posts belong to the feed is up to the Source; the one for the database
// has only those that open a thread. A pass shows each of them exactly once:
// first what the user has not seen (a mix of the newest posts, openings of
// active threads and random older posts), then what they have. After that the next pass starts, so the feed
// never ends. The whole state travels in the cursor and is tied to a snapshot
// taken when the feed was opened. Posts added later therefore cannot shift
// anything; they join in the next pass, or when the feed is opened anew.
package feed

import (
	"context"
	"math"
	"slices"
)

const (
	// Gap is how many other posts should separate two from one thread. When
	// every thread has a single post here, it only matters where one pass meets
	// the next. With fewer threads they are as far apart as they can be.
	Gap = 12
	// MaxLimit is the longest page.
	MaxLimit = 50

	// lookahead is how far into a stream to search for another thread.
	lookahead = 32
	// The random order visits slices of the key space in a shuffled order.
	buckets    = 64
	bucketSize = 1 << 32 / buckets
)

// Item names a post. It says nothing about its author.
type Item struct {
	Post, Thread int64
}

// View fixes what a feed works with, so that later changes do not move it.
type View struct {
	User   int64
	Newest int64 // newest post number
	Floor  int64 // posts above it count as new
	Seen   int64 // position in the user's history of seen posts
}

// Active is the opening post of a thread with a new post; Last is the number
// of that thread's newest post within the View.
type Active struct {
	Item
	Last int64
}

// Source supplies posts. All methods leave out posts above v.Newest and those
// that do not belong to the feed, such as deleted ones and, for now, replies. "Seen" means seen at v.Seen; later marks do not count. SQL is the
// implementation for the real database.
type Source interface {
	// Open takes a snapshot for a new feed.
	Open(ctx context.Context, user int64) (View, error)
	// Newest returns the current newest post number.
	Newest(ctx context.Context) (int64, error)
	// New lists unseen posts in (v.Floor, below), newest first.
	New(ctx context.Context, v View, below int64, limit int) ([]Item, error)
	// Active lists unseen opening posts up to v.Floor of threads that have any
	// post, even a deleted one, above it, with Last < below, highest first.
	Active(ctx context.Context, v View, below int64, limit int) ([]Active, error)
	// Older lists the unseen posts New and Active leave out, with Key in
	// [from, to), ordered by Key.
	Older(ctx context.Context, v View, from, to int64, limit int) ([]Item, error)
	// Seen lists the seen posts the same way.
	Seen(ctx context.Context, v View, from, to int64, limit int) ([]Item, error)
}

// Key scatters post numbers over [0, 2^32). SQL uses the same formula.
func Key(post int64) int64 { return post * keyFactor % (1 << 32) }

const keyFactor = 2654435761

type Page struct {
	// Items never repeat within a page. A page can be shorter than asked for
	// when there are few posts, and is empty only when there are none at all.
	Items []Item
	// Next continues the feed. It is always set.
	Next string
}

// Get returns one page. An empty cursor opens a new feed, for which seed picks
// the random order; otherwise seed is ignored. It returns ErrCursor for a
// cursor that did not come from here; open a new feed then.
func Get(ctx context.Context, src Source, user int64, cursor string, seed uint64, limit int) (Page, error) {
	limit = min(max(limit, 1), MaxLimit)
	var st state
	var err error
	if cursor == "" {
		v, err := src.Open(ctx, user)
		if err != nil {
			return Page{}, err
		}
		st = state{View: v, seed: seed}
		st.rewind()
	} else if st, err = decode(cursor); err != nil {
		return Page{}, err
	}
	st.User = user

	r := &reader{src: src, st: &st, order: bucketOrder(st.seed)}
	var page Page
	inPage := map[int64]bool{}
	for restarted := false; len(page.Items) < limit; {
		it, s, err := r.pick(ctx)
		if err != nil {
			return Page{}, err
		}
		if s < 0 {
			if restarted {
				break // nothing to show
			}
			restarted = true
			newest, err := src.Newest(ctx)
			if err != nil {
				return Page{}, err
			}
			st.Newest = max(st.Newest, newest)
			st.rewind()
			r.reset()
			continue
		}
		if inPage[it.Post] {
			break // went around; the next page goes on from here
		}
		restarted = false
		inPage[it.Post] = true
		page.Items = append(page.Items, it)
		st.take(s, it)
		r.drop(s, it)
	}
	page.Next = st.encode()
	return page, nil
}

const (
	streamNew = iota
	streamActive
	streamOlder
	streamSeen
	streams
)

// state is what the cursor holds.
type state struct {
	View
	seed   uint64
	slot   uint64 // posts shown in this pass
	pos    [streams]position
	recent []Item // last shown, newest at the end
}

// position is a place in one stream. Ranks grow along the stream.
type position struct {
	after int64   // everything up to this rank is done
	end   int64   // nothing is above this rank
	taken []int64 // ranks above after that are done too, ascending
}

func (st *state) rewind() {
	st.slot = 0
	for i := range st.pos {
		st.pos[i] = position{after: math.MinInt64, end: math.MaxInt64}
	}
}

func (st *state) take(s int, it Item) {
	st.slot++
	st.recent = append(st.recent, it)
	if len(st.recent) > Gap {
		st.recent = st.recent[1:]
	}
}

// ranked is an item with its place in a stream.
type ranked struct {
	Item
	rank int64
}

// reader keeps the upcoming items of every stream for one request.
type reader struct {
	src   Source
	st    *state
	order [buckets]int64
	ahead [streams][]ranked
	full  [streams]bool // ahead reaches the end of the stream
}

func (r *reader) reset() {
	r.ahead = [streams][]ranked{}
	r.full = [streams]bool{}
}

// fill makes sure the next lookahead items of a stream are known. Taken ones
// count too, so the view does not depend on the page size.
func (r *reader) fill(ctx context.Context, s int) error {
	p := &r.st.pos[s]
	if r.full[s] || len(r.ahead[s]) >= lookahead {
		return nil
	}
	after := p.after
	if n := len(r.ahead[s]); n > 0 {
		after = r.ahead[s][n-1].rank
	}
	want := lookahead + MaxLimit - len(r.ahead[s])
	got, err := r.read(ctx, s, after, p.end, want)
	if err != nil {
		return err
	}
	r.ahead[s] = append(r.ahead[s], got...)
	if len(got) < want {
		r.full[s] = true
		p.end = p.after
		if n := len(r.ahead[s]); n > 0 {
			p.end = r.ahead[s][n-1].rank
		}
	}
	return nil
}

// read fetches items with after < rank <= end.
func (r *reader) read(ctx context.Context, s int, after, end int64, limit int) (out []ranked, err error) {
	if after >= end {
		return nil, nil
	}
	v := r.st.View
	switch s {
	case streamNew:
		items, err := r.src.New(ctx, v, below(after, v.Newest), limit)
		for _, it := range items {
			out = append(out, ranked{it, -it.Post})
		}
		return out, err
	case streamActive:
		items, err := r.src.Active(ctx, v, below(after, v.Newest), limit)
		for _, it := range items {
			out = append(out, ranked{it.Item, -it.Last})
		}
		return out, err
	}
	fetch := r.src.Older
	if s == streamSeen {
		fetch = r.src.Seen
	}
	first := max(after+1, 0)
	for i := first / bucketSize; i < buckets && len(out) < limit; i++ {
		start := i * bucketSize // ranks of this bucket
		if start > end {
			break
		}
		shift := r.order[i]*bucketSize - start
		from := max(first, start) + shift
		to := min(end, start+bucketSize-1) + shift + 1
		items, err := fetch(ctx, v, from, to, limit-len(out))
		if err != nil {
			return nil, err
		}
		for _, it := range items {
			out = append(out, ranked{it, Key(it.Post) - shift})
		}
	}
	return out, nil
}

// below turns a rank of a newest-first stream into an exclusive upper bound.
func below(after, newest int64) int64 {
	if after < -newest {
		return newest + 1
	}
	return -after
}

// pick chooses the next item, or stream -1 at the end of a pass.
func (r *reader) pick(ctx context.Context) (Item, int, error) {
	order := []int{streamNew, streamActive, streamOlder}
	// Out of ten posts about five are new and two open active threads.
	switch n := mix(r.st.seed^mix(r.st.slot)) % 10; {
	case n >= 7:
		order = []int{streamOlder, streamNew, streamActive}
	case n >= 5:
		order = []int{streamActive, streamNew, streamOlder}
	}
	for _, group := range [][]int{order, {streamSeen}} {
		best, from, bestScore := Item{}, -1, -1
		for _, s := range group {
			if err := r.fill(ctx, s); err != nil {
				return Item{}, -1, err
			}
			for _, c := range r.ahead[s][:min(lookahead, len(r.ahead[s]))] {
				if slices.Contains(r.st.pos[s].taken, c.rank) {
					continue
				}
				score := r.st.distance(c.Item)
				if score > bestScore {
					best, from, bestScore = c.Item, s, score
				}
				if score == fresh {
					return c.Item, s, nil
				}
			}
		}
		if from >= 0 {
			return best, from, nil
		}
	}
	return Item{}, -1, nil
}

const fresh = (Gap+1)*(Gap+1) - 1

// distance says how long ago the post, and then its thread, was shown.
func (st *state) distance(it Item) int {
	post, thread := Gap, Gap
	for i, r := range st.recent {
		ago := len(st.recent) - 1 - i
		if r.Thread == it.Thread {
			thread = ago
		}
		if r.Post == it.Post {
			post = ago
		}
	}
	return post*(Gap+1) + thread
}

// drop marks an item as done and moves the position over finished items.
func (r *reader) drop(s int, it Item) {
	p, ahead := &r.st.pos[s], r.ahead[s]
	i := slices.IndexFunc(ahead, func(c ranked) bool { return c.Item == it })
	at, _ := slices.BinarySearch(p.taken, ahead[i].rank)
	p.taken = slices.Insert(p.taken, at, ahead[i].rank)
	for len(ahead) > 0 {
		// Taken items that were deleted since then are not in ahead.
		for len(p.taken) > 0 && p.taken[0] < ahead[0].rank {
			p.taken = p.taken[1:]
		}
		if len(p.taken) == 0 || p.taken[0] != ahead[0].rank {
			break
		}
		p.after = ahead[0].rank
		p.taken, ahead = p.taken[1:], ahead[1:]
	}
	r.ahead[s] = ahead
}

// mix is the splitmix64 finalizer.
func mix(x uint64) uint64 {
	x += 0x9E3779B97F4A7C15
	x = (x ^ x>>30) * 0xBF58476D1CE4E5B9
	x = (x ^ x>>27) * 0x94D049BB133111EB
	return x ^ x>>31
}

func bucketOrder(seed uint64) (o [buckets]int64) {
	for i := range o {
		o[i] = int64(i)
	}
	for i := buckets - 1; i > 0; i-- {
		seed = mix(seed)
		j := int(seed % uint64(i+1))
		o[i], o[j] = o[j], o[i]
	}
	return o
}
