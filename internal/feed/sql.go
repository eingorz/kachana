package feed

import (
	"context"
	"database/sql"
	"strings"
)

const (
	// The newest third of what the feed shows counts as new, at most this many.
	maxNew = 300
	// MaxMark is the most posts one MarkSeen call takes.
	MaxMark = 100
)

// SQL reads posts from the Kachana database with schema.sql applied.
type SQL struct{ DB *sql.DB }

// shown decides what belongs to the feed: for now only the posts that open a
// thread, archived ones too. Without the second line replies come back; the
// rest of the package can handle them. Mirror a change in memory.shown.
const shown = `(p.deleted = 0
	AND p.id = p.thread_id)`

const (
	key      = `(p.id * 2654435761 % 4294967296)`
	seenCond = `EXISTS (SELECT 1 FROM seen s WHERE s.user_id = ?1 AND s.post_id = p.id AND s.id <= ?2)`

	openQuery = `SELECT
		(SELECT coalesce(max(id), 0) FROM posts),
		(SELECT coalesce(max(id), 0) FROM seen),
		(SELECT count(*) FROM posts p WHERE ` + shown + `)`

	floorQuery = `SELECT p.id FROM posts p WHERE p.id <= ? AND ` + shown + ` ORDER BY p.id DESC LIMIT 1 OFFSET ?`

	newQuery = `SELECT p.id, p.thread_id FROM posts p
		WHERE p.id > ?3 AND p.id <= ?4 AND p.id < ?5 AND ` + shown + ` AND NOT ` + seenCond + `
		ORDER BY p.id DESC LIMIT ?6`

	// + keeps SQLite on the primary key. Above the floor are the replies in at
	// most maxNew threads and the latest ones elsewhere.
	activeQuery = `SELECT p.id, p.thread_id, a.last
		FROM (SELECT thread_id, max(id) AS last FROM posts
			WHERE id > ?3 AND id <= ?4 GROUP BY +thread_id) a
		CROSS JOIN posts p ON p.id = a.thread_id
		WHERE p.id <= ?3 AND a.last < ?5 AND ` + shown + ` AND NOT ` + seenCond + `
		ORDER BY a.last DESC LIMIT ?6`

	olderQuery = `SELECT p.id, p.thread_id FROM posts p
		WHERE ` + key + ` >= ?5 AND ` + key + ` < ?6 AND ` + shown + ` AND p.id <= ?3 AND NOT ` + seenCond + `
			AND NOT (p.id = p.thread_id AND EXISTS (SELECT 1 FROM posts a
				WHERE a.thread_id = p.id AND a.id > ?3 AND a.id <= ?4))
		ORDER BY ` + key + ` LIMIT ?7`

	seenQuery = `SELECT p.id, p.thread_id FROM posts p
		WHERE ` + key + ` >= ?4 AND ` + key + ` < ?5 AND ` + shown + ` AND p.id <= ?3 AND ` + seenCond + `
		ORDER BY ` + key + ` LIMIT ?6`
)

func (q SQL) Open(ctx context.Context, user int64) (View, error) {
	v := View{User: user}
	var count int64
	if err := q.DB.QueryRowContext(ctx, openQuery).Scan(&v.Newest, &v.Seen, &count); err != nil {
		return v, err
	}
	err := q.DB.QueryRowContext(ctx, floorQuery, v.Newest, min(maxNew, (count+2)/3)).Scan(&v.Floor)
	if err == sql.ErrNoRows {
		err = nil
	}
	return v, err
}

func (q SQL) Newest(ctx context.Context) (n int64, err error) {
	err = q.DB.QueryRowContext(ctx, "SELECT coalesce(max(id), 0) FROM posts").Scan(&n)
	return n, err
}

func (q SQL) New(ctx context.Context, v View, below int64, limit int) ([]Item, error) {
	return q.items(ctx, newQuery, v.User, v.Seen, v.Floor, v.Newest, below, limit)
}

func (q SQL) Active(ctx context.Context, v View, below int64, limit int) (out []Active, err error) {
	rows, err := q.DB.QueryContext(ctx, activeQuery, v.User, v.Seen, v.Floor, v.Newest, below, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a Active
		if err := rows.Scan(&a.Post, &a.Thread, &a.Last); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (q SQL) Older(ctx context.Context, v View, from, to int64, limit int) ([]Item, error) {
	return q.items(ctx, olderQuery, v.User, v.Seen, v.Floor, v.Newest, from, to, limit)
}

func (q SQL) Seen(ctx context.Context, v View, from, to int64, limit int) ([]Item, error) {
	return q.items(ctx, seenQuery, v.User, v.Seen, v.Newest, from, to, limit)
}

func (q SQL) items(ctx context.Context, query string, args ...any) (out []Item, err error) {
	rows, err := q.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var it Item
		if err := rows.Scan(&it.Post, &it.Thread); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// MarkSeen records posts the user has really looked at. Repeated, unknown and
// deleted numbers are fine; anything beyond MaxMark is ignored.
func (q SQL) MarkSeen(ctx context.Context, user int64, posts []int64) error {
	posts = posts[:min(len(posts), MaxMark)]
	if len(posts) == 0 {
		return nil
	}
	args := []any{user}
	for _, p := range posts {
		args = append(args, p)
	}
	_, err := q.DB.ExecContext(ctx, `INSERT OR IGNORE INTO seen (user_id, post_id)
		SELECT ?, id FROM posts WHERE id IN (?`+strings.Repeat(",?", len(posts)-1)+`)`, args...)
	return err
}
