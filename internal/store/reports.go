package store

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"path/filepath"
	"time"
)

// ErrReported means that the person has already reported the post.
var ErrReported = errors.New("already reported")

// Report is what one person says about a post. Handlers must not pass Reporter
// on to a moderator; see web.viewReport.
type Report struct {
	ID        int64
	Reporter  string
	Reason    string
	CreatedAt time.Time
}

// Reported is a post with its open reports, oldest first.
type Reported struct {
	Post    Post
	Board   string
	Subject string // of the thread
	Reports []Report
}

// Report tells the moderators about a post. Whose post it is plays no role.
func (s *Store) Report(ctx context.Context, post, user int64, reason string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT 1 FROM posts WHERE id = ? AND deleted = 0", post).Scan(&n); err != nil {
			return notFound(err)
		}
		res, err := tx.ExecContext(ctx, "INSERT INTO reports (post_id, user_id, reason, created_at) VALUES (?, ?, ?, ?) ON CONFLICT DO NOTHING",
			post, user, reason, s.now())
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return errors.Join(err, ErrReported)
		}
		return nil
	})
}

// Reported lists posts with open reports, the ones waiting longest first.
func (s *Store) Reported(ctx context.Context, limit int) ([]Reported, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT b.slug, t.subject, `+postCols+` FROM (
			SELECT post_id, min(id) first FROM reports WHERE closed_at IS NULL GROUP BY post_id ORDER BY first LIMIT ?) r
		JOIN posts p ON p.id = r.post_id JOIN threads t ON t.id = p.thread_id JOIN boards b ON b.id = t.board_id`+postJoins+`ORDER BY r.first`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Reported
	var ids []int64
	at := map[int64]int{}
	for rows.Next() {
		var r Reported
		if r.Post, err = scanPost(rows, &r.Board, &r.Subject); err != nil {
			return nil, err
		}
		at[r.Post.ID] = len(out)
		ids = append(ids, r.Post.ID)
		out = append(out, r)
	}
	if err := rows.Err(); err != nil || len(out) == 0 {
		return nil, err
	}
	list, args := inList(ids)
	rr, err := s.db.QueryContext(ctx, `SELECT r.post_id, r.id, u.name, r.reason, r.created_at FROM reports r JOIN users u ON u.id = r.user_id
		WHERE r.closed_at IS NULL AND r.post_id IN `+list+` ORDER BY r.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rr.Close()
	for rr.Next() {
		var post, created int64
		var r Report
		if err := rr.Scan(&post, &r.ID, &r.Reporter, &r.Reason, &created); err != nil {
			return nil, err
		}
		r.CreatedAt = time.Unix(created, 0)
		out[at[post]].Reports = append(out[at[post]].Reports, r)
	}
	return out, rr.Err()
}

// CloseReports closes the reports of a post up to the last one that was seen.
func (s *Store) CloseReports(ctx context.Context, post, last int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "UPDATE reports SET closed_at = ? WHERE post_id = ? AND id <= ? AND closed_at IS NULL", s.now(), post, last)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err // somebody else was faster
		}
		return s.record(ctx, tx, ActReportClose, number(post), "", time.Time{})
	})
}

// dropReports closes the reports of posts that are going away.
func (s *Store) dropReports(ctx context.Context, tx *sql.Tx, posts string, id int64) error {
	_, err := tx.ExecContext(ctx, "UPDATE reports SET reason = '', closed_at = coalesce(closed_at, ?) WHERE post_id "+posts, s.now(), id)
	return err
}

func (s *Store) OpenReports(ctx context.Context) (n int, err error) {
	err = s.db.QueryRowContext(ctx, "SELECT count(*) FROM reports WHERE closed_at IS NULL").Scan(&n)
	return
}

// Totals are the numbers for the overview.
type Totals struct{ Users, Banned, Posts, Threads, Archived int }

func (s *Store) Totals(ctx context.Context) (t Totals, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM users),
		(SELECT count(*) FROM users WHERE banned = 1 AND (banned_until IS NULL OR banned_until > ?)),
		(SELECT count(*) FROM posts WHERE deleted = 0), (SELECT count(*) FROM threads),
		(SELECT count(*) FROM threads WHERE archived_at IS NOT NULL)`, s.now()).Scan(&t.Users, &t.Banned, &t.Posts, &t.Threads, &t.Archived)
	return
}

// Size is how much the database and the uploads take on the disk.
func (s *Store) Size() (total int64, err error) {
	add := func(_ string, e fs.DirEntry, err error) error {
		if err == nil && e.Type().IsRegular() {
			var fi fs.FileInfo
			if fi, err = e.Info(); err == nil {
				total += fi.Size()
			}
		}
		if errors.Is(err, fs.ErrNotExist) {
			return nil // deleted meanwhile
		}
		return err
	}
	for _, name := range []string{DatabaseName, DatabaseName + "-wal", DatabaseName + "-shm", "uploads"} {
		if err := filepath.WalkDir(filepath.Join(s.dir, name), add); err != nil {
			return 0, err
		}
	}
	return total, nil
}
