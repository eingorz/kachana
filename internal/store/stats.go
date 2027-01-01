package store

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

// Stats are counted from what the database has anyway; nothing is collected for
// them. Posts that were deleted do not count.
type Stats struct {
	Posts, Threads int
	Signed         int // people with a post under their name
	Slots          []Slot
	Boards         []BoardStat
	Live           []ThreadStat
	Reactions      []ReactionStat
	Images         int
	Animations     int
	Videos         int
	Open, Closed   int // reports: open now, closed in the period
	Admin          *AdminStats
	First          time.Time // the oldest post or thread in the period
}

// Slot is a quarter of an hour, which fits into the hours and days of every
// time zone.
type Slot struct {
	At             time.Time
	Posts, Threads int
}

type BoardStat struct {
	Slug, Name     string
	Posts, Threads int
}

type ThreadStat struct {
	ID    int64
	Posts int
}

type ReactionStat struct {
	Reaction
	Count int
}

// AdminStats say who wrote what. Handlers must not ask for them when a
// moderator is looking.
type AdminStats struct {
	Anon    int // anonymous posts
	Writers int // people with a post, also an anonymous one
	People  []PersonStat
	Files   []SizeStat
}

type PersonStat struct {
	Name        string
	Posts, Anon int
}

// SizeStat is how much the files of the posts from one quarter of an hour take.
type SizeStat struct {
	At    time.Time
	Bytes int64
}

const slot = 900 // seconds

// Stats counts everything since a moment, zero for all. Only an admin may see
// the numbers that are connected with people.
func (s *Store) Stats(ctx context.Context, since time.Time, limit int, admin bool) (*Stats, error) {
	from := int64(0)
	if !since.IsZero() {
		from = since.Unix()
	}
	st := &Stats{}
	each := func(scan func(*sql.Rows) error, q string, args ...any) error {
		rows, err := s.db.QueryContext(ctx, q, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if err := scan(rows); err != nil {
				return err
			}
		}
		return rows.Err()
	}
	if err := each(func(r *sql.Rows) error {
		var at int64
		var x Slot
		if err := r.Scan(&at, &x.Posts, &x.Threads); err != nil {
			return err
		}
		x.At = time.Unix(at*slot, 0)
		st.Posts, st.Threads = st.Posts+x.Posts, st.Threads+x.Threads
		st.Slots = append(st.Slots, x)
		return nil
	}, `SELECT at, sum(posts), sum(threads) FROM (
			SELECT created_at / ?2 at, count(*) posts, 0 threads FROM posts WHERE deleted = 0 AND created_at >= ?1 GROUP BY 1
			UNION ALL SELECT created_at / ?2, 0, count(*) FROM threads WHERE created_at >= ?1 GROUP BY 1)
		GROUP BY at ORDER BY at`, from, slot); err != nil {
		return nil, err
	}
	if len(st.Slots) > 0 {
		st.First = st.Slots[0].At
	}
	if err := each(func(r *sql.Rows) error {
		var x BoardStat
		err := r.Scan(&x.Slug, &x.Name, &x.Posts, &x.Threads)
		st.Boards = append(st.Boards, x)
		return err
	}, `SELECT b.slug, b.name, coalesce(p.n, 0), (SELECT count(*) FROM threads t WHERE t.board_id = b.id AND t.created_at >= ?1) FROM boards b
		LEFT JOIN (SELECT t.board_id, count(*) n FROM posts p JOIN threads t ON t.id = p.thread_id
			WHERE p.deleted = 0 AND p.created_at >= ?1 GROUP BY t.board_id) p ON p.board_id = b.id
		ORDER BY 3 DESC, 4 DESC, b.slug`, from); err != nil {
		return nil, err
	}
	if err := each(func(r *sql.Rows) error {
		var x ThreadStat
		err := r.Scan(&x.ID, &x.Posts)
		st.Live = append(st.Live, x)
		return err
	}, `SELECT thread_id, count(*) FROM posts WHERE deleted = 0 AND created_at >= ? GROUP BY thread_id ORDER BY 2 DESC, 1 DESC LIMIT ?`, from, limit); err != nil {
		return nil, err
	}
	if err := each(func(r *sql.Rows) error {
		var x ReactionStat
		err := r.Scan(&x.ID, &x.Name, &x.Key, &x.Count)
		st.Reactions = append(st.Reactions, x)
		return err
	}, `SELECT r.id, r.name, f.key, count(*) FROM post_reactions x JOIN posts p ON p.id = x.post_id JOIN reactions r ON r.id = x.reaction_id
		JOIN files f ON f.id = r.file_id WHERE p.created_at >= ? GROUP BY r.id ORDER BY 4 DESC, r.position, r.id LIMIT ?`, from, limit); err != nil {
		return nil, err
	}
	if err := each(func(r *sql.Rows) error {
		var mime string
		var n int
		err := r.Scan(&mime, &n)
		switch {
		case strings.HasPrefix(mime, "video/"):
			st.Videos += n
		case mime == "image/gif":
			st.Animations += n
		default:
			st.Images += n
		}
		return err
	}, `SELECT f.mime, count(*) FROM posts p JOIN files f ON f.id = p.file_id WHERE p.deleted = 0 AND f.missing = 0 AND p.created_at >= ? GROUP BY 1`, from); err != nil {
		return nil, err
	}
	if err := s.db.QueryRowContext(ctx, `SELECT
		(SELECT count(DISTINCT user_id) FROM posts WHERE deleted = 0 AND anon_number IS NULL AND created_at >= ?1),
		(SELECT count(*) FROM reports WHERE closed_at IS NULL), (SELECT count(*) FROM reports WHERE closed_at >= ?1)`, from).
		Scan(&st.Signed, &st.Open, &st.Closed); err != nil || !admin {
		return st, err
	}

	a := &AdminStats{}
	st.Admin = a
	if err := s.db.QueryRowContext(ctx, `SELECT count(anon_number), count(DISTINCT user_id) FROM posts WHERE deleted = 0 AND created_at >= ?`, from).
		Scan(&a.Anon, &a.Writers); err != nil {
		return nil, err
	}
	if err := each(func(r *sql.Rows) error {
		var x PersonStat
		err := r.Scan(&x.Name, &x.Posts, &x.Anon)
		a.People = append(a.People, x)
		return err
	}, `SELECT u.name, count(*), count(p.anon_number) FROM posts p JOIN users u ON u.id = p.user_id
		WHERE p.deleted = 0 AND p.created_at >= ? GROUP BY u.id ORDER BY 2 DESC, u.name_key LIMIT ?`, from, limit); err != nil {
		return nil, err
	}
	return st, each(func(r *sql.Rows) error {
		var at int64
		var x SizeStat
		err := r.Scan(&at, &x.Bytes)
		x.At = time.Unix(at*slot, 0)
		a.Files = append(a.Files, x)
		return err
	}, `SELECT p.created_at / ?2, sum(f.size) FROM posts p JOIN files f ON f.id = p.file_id
		WHERE p.deleted = 0 AND f.missing = 0 AND p.created_at >= ?1 GROUP BY 1 ORDER BY 1`, from, slot)
}
