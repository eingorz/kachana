package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/eingorz/kachana/internal/markup"
	"github.com/eingorz/kachana/internal/media"
	"github.com/eingorz/kachana/internal/video"
)

type Category struct {
	ID       int64
	Name     string
	Position int
	Boards   []Board
}

type Board struct {
	ID          int64
	Slug        string
	Name        string
	Description string
	CategoryID  int64
	Position    int
	ThreadLimit int
	Threads     int // live ones
	Archived    int
}

const boardSelect = `SELECT b.id, b.slug, b.name, b.description, b.category_id, b.position, b.thread_limit,
	(SELECT count(*) FROM threads t WHERE t.board_id = b.id AND t.archived_at IS NULL),
	(SELECT count(*) FROM threads t WHERE t.board_id = b.id AND t.archived_at IS NOT NULL) FROM boards b `

func scanBoard(row interface{ Scan(...any) error }) (b Board, err error) {
	err = notFound(row.Scan(&b.ID, &b.Slug, &b.Name, &b.Description, &b.CategoryID, &b.Position, &b.ThreadLimit, &b.Threads, &b.Archived))
	return
}

// Categories returns all categories with their boards.
func (s *Store) Categories(ctx context.Context) ([]Category, error) { return categories(ctx, s.db) }

// querier is the database or a transaction.
type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func categories(ctx context.Context, db querier) ([]Category, error) {
	rows, err := db.QueryContext(ctx, "SELECT id, name, position FROM categories ORDER BY position, id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Category
	at := map[int64]int{}
	for rows.Next() {
		var c Category
		if err := rows.Scan(&c.ID, &c.Name, &c.Position); err != nil {
			return nil, err
		}
		at[c.ID] = len(out)
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	br, err := db.QueryContext(ctx, boardSelect+"ORDER BY b.position, b.slug")
	if err != nil {
		return nil, err
	}
	defer br.Close()
	for br.Next() {
		b, err := scanBoard(br)
		if err != nil {
			return nil, err
		}
		if i, ok := at[b.CategoryID]; ok {
			out[i].Boards = append(out[i].Boards, b)
		}
	}
	return out, br.Err()
}

func (s *Store) Board(ctx context.Context, slug string) (Board, error) {
	return scanBoard(s.db.QueryRowContext(ctx, boardSelect+"WHERE b.slug = ?", slug))
}

// SaveCategory renames the category. It creates one at the end when the ID is 0.
func (s *Store) SaveCategory(ctx context.Context, c Category) (int64, error) {
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if c.ID == 0 {
			res, err := tx.ExecContext(ctx, "INSERT INTO categories (name, position) SELECT ?, coalesce(max(position) + 1, 0) FROM categories", c.Name)
			if err != nil {
				return err
			}
			if c.ID, err = res.LastInsertId(); err != nil {
				return err
			}
			return s.record(ctx, tx, ActCategoryNew, c.Name, "", time.Time{})
		}
		var was string
		if err := tx.QueryRowContext(ctx, "SELECT name FROM categories WHERE id = ?", c.ID).Scan(&was); err != nil || was == c.Name {
			return notFound(err)
		}
		if _, err := tx.ExecContext(ctx, "UPDATE categories SET name = ? WHERE id = ?", c.Name, c.ID); err != nil {
			return err
		}
		return s.record(ctx, tx, ActCategoryEdit, c.Name, renamed(was, c.Name), time.Time{})
	})
	return c.ID, err
}

func slashed(slug string) string { return "/" + slug + "/" }

const atEnd = "(SELECT coalesce(max(position) + 1, 0) FROM boards WHERE category_id = ?)"

// SaveBoard changes the board, or creates one when the ID is 0. Its place among
// the others stays; a new one and one that changes the category go to the end.
// The category 0 stands for the present one.
func (s *Store) SaveBoard(ctx context.Context, b Board) (int64, error) {
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM boards WHERE slug = ? AND id <> ?", b.Slug, b.ID).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrNameTaken
		}
		var was Board
		if b.ID != 0 {
			var err error
			if was, err = scanBoard(tx.QueryRowContext(ctx, boardSelect+"WHERE b.id = ?", b.ID)); err != nil {
				return err
			}
			if b.CategoryID == 0 {
				b.CategoryID = was.CategoryID
			}
		}
		if err := tx.QueryRowContext(ctx, "SELECT id FROM categories WHERE id = ?", b.CategoryID).Scan(&n); err != nil {
			return notFound(err)
		}
		if b.ID == 0 {
			res, err := tx.ExecContext(ctx, `INSERT INTO boards (slug, name, description, category_id, position, thread_limit)
				VALUES (?, ?, ?, ?, `+atEnd+`, ?)`, b.Slug, b.Name, b.Description, b.CategoryID, b.CategoryID, b.ThreadLimit)
			if err != nil {
				return err
			}
			if b.ID, err = res.LastInsertId(); err != nil {
				return err
			}
			return s.record(ctx, tx, ActBoardNew, slashed(b.Slug), "", time.Time{})
		}
		b.Position, b.Threads, b.Archived = was.Position, was.Threads, was.Archived
		if b == was {
			return nil
		}
		if err := spread(ctx, tx, was.CategoryID); err != nil {
			return err
		}
		if b.CategoryID != was.CategoryID {
			if _, err := tx.ExecContext(ctx, "UPDATE boards SET position = "+atEnd+", category_id = ? WHERE id = ?", b.CategoryID, b.CategoryID, b.ID); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE boards SET slug = ?, name = ?, description = ?, thread_limit = ? WHERE id = ?",
			b.Slug, b.Name, b.Description, b.ThreadLimit, b.ID); err != nil {
			return err
		}
		if err := s.archiveOverflow(ctx, tx, b.ID); err != nil {
			return err
		}
		return s.record(ctx, tx, ActBoardEdit, slashed(b.Slug), renamed(slashed(was.Slug), slashed(b.Slug)), time.Time{})
	})
	return b.ID, err
}

// deleteEmpty takes an SQL expression for the name in the log.
func (s *Store) deleteEmpty(ctx context.Context, a Action, table, name, child, column string, id int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM "+child+" WHERE "+column+" = ?", id).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrNotEmpty
		}
		var about string
		if err := tx.QueryRowContext(ctx, "DELETE FROM "+table+" WHERE id = ? RETURNING "+name, id).Scan(&about); err != nil {
			return notFound(err)
		}
		return s.record(ctx, tx, a, about, "", time.Time{})
	})
}

func (s *Store) DeleteBoard(ctx context.Context, id int64) error {
	return s.deleteEmpty(ctx, ActBoardDelete, "boards", "'/' || slug || '/'", "threads", "board_id", id)
}

func (s *Store) DeleteCategory(ctx context.Context, id int64) error {
	return s.deleteEmpty(ctx, ActCategoryDelete, "categories", "name", "boards", "category_id", id)
}

// archiveOverflow moves the least recently bumped threads to the archive.
func (s *Store) archiveOverflow(ctx context.Context, tx *sql.Tx, board int64) error {
	_, err := tx.ExecContext(ctx, `UPDATE threads SET archived_at = ?1, rev = rev + 1 WHERE id IN (
		SELECT id FROM threads WHERE board_id = ?2 AND archived_at IS NULL ORDER BY bumped_at DESC, id DESC
		LIMIT -1 OFFSET (SELECT thread_limit FROM boards WHERE id = ?2))`, s.now(), board)
	return err
}

type Thread struct {
	ID        int64
	BoardID   int64
	BoardSlug string
	BoardName string
	Subject   string
	CreatedAt time.Time
	BumpedAt  time.Time
	Locked    bool
	Archived  bool
	Replies   int
	Images    int
	Rev       int64 // see ThreadRev
	OP        Post
}

// Post includes the author even when the post is anonymous. Handlers must not
// pass it to a template; see web.postView.
type Post struct {
	ID         int64
	ThreadID   int64
	UserID     int64 // 0 = unknown
	UserName   string
	AvatarKey  string
	Role       Role
	AnonNumber int // 0 = posted under the name
	Body       string
	File       *File
	CreatedAt  time.Time
	Deleted    bool
}

const postCols = `p.id, p.thread_id, coalesce(p.user_id, 0), coalesce(u.name, ''), CASE WHEN a.missing = 0 THEN a.key ELSE '' END, coalesce(u.role, ''),
	coalesce(p.anon_number, 0), p.body, p.created_at, p.deleted,
	f.id, coalesce(f.key, ''), coalesce(f.mime, ''), coalesce(f.size, 0), coalesce(f.width, 0), coalesce(f.height, 0), coalesce(f.duration, 0), coalesce(f.missing, 0)`
const postJoins = ` LEFT JOIN users u ON u.id = p.user_id LEFT JOIN files a ON a.id = u.avatar_file_id LEFT JOIN files f ON f.id = p.file_id `

func scanPost(row interface{ Scan(...any) error }, before ...any) (p Post, err error) {
	var created, duration int64
	var fid sql.NullInt64
	var f File
	dest := append(before, &p.ID, &p.ThreadID, &p.UserID, &p.UserName, &p.AvatarKey, &p.Role, &p.AnonNumber, &p.Body, &created, &p.Deleted,
		&fid, &f.Key, &f.Mime, &f.Size, &f.Width, &f.Height, &duration, &f.Missing)
	if err = row.Scan(dest...); err != nil {
		return p, notFound(err)
	}
	p.CreatedAt = time.Unix(created, 0)
	if fid.Valid {
		f.ID, f.Duration = fid.Int64, time.Duration(duration)*time.Millisecond
		p.File = &f
	}
	return p, nil
}

const threadSelect = `SELECT t.id, t.rev, t.board_id, b.slug, b.name, t.subject, t.created_at, t.bumped_at, t.locked, t.archived_at IS NOT NULL,
	(SELECT count(*) - 1 FROM posts x WHERE x.thread_id = t.id),
	(SELECT count(*) FROM posts x WHERE x.thread_id = t.id AND x.file_id IS NOT NULL), ` + postCols + `
	FROM threads t JOIN boards b ON b.id = t.board_id JOIN posts p ON p.id = t.id` + postJoins

func scanThread(row interface{ Scan(...any) error }) (Thread, error) {
	var t Thread
	var created, bumped int64
	op, err := scanPost(row, &t.ID, &t.Rev, &t.BoardID, &t.BoardSlug, &t.BoardName, &t.Subject, &created, &bumped, &t.Locked, &t.Archived, &t.Replies, &t.Images)
	t.OP, t.CreatedAt, t.BumpedAt = op, time.Unix(created, 0), time.Unix(bumped, 0)
	return t, err
}

func (s *Store) threads(ctx context.Context, rest string, args ...any) ([]Thread, error) {
	rows, err := s.db.QueryContext(ctx, threadSelect+rest, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Thread
	for rows.Next() {
		t, err := scanThread(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ThreadRev changes whenever something in the thread does.
func (s *Store) ThreadRev(ctx context.Context, id int64) (rev int64, err error) {
	err = notFound(s.db.QueryRowContext(ctx, "SELECT rev FROM threads WHERE id = ?", id).Scan(&rev))
	return rev, err
}

func touch(ctx context.Context, tx *sql.Tx, thread int64) error {
	_, err := tx.ExecContext(ctx, "UPDATE threads SET rev = rev + 1 WHERE id = ?", thread)
	return err
}

func (s *Store) Thread(ctx context.Context, id int64) (Thread, error) {
	return scanThread(s.db.QueryRowContext(ctx, threadSelect+"WHERE t.id = ?", id))
}

// LiveThreads lists a board by last bump. A limit of -1 returns all.
func (s *Store) LiveThreads(ctx context.Context, board int64, limit, offset int) ([]Thread, error) {
	return s.threads(ctx, "WHERE t.board_id = ? AND t.archived_at IS NULL ORDER BY t.bumped_at DESC, t.id DESC LIMIT ? OFFSET ?", board, limit, offset)
}

func (s *Store) ArchivedThreads(ctx context.Context, board int64, limit, offset int) ([]Thread, error) {
	return s.threads(ctx, "WHERE t.board_id = ? AND t.archived_at IS NOT NULL ORDER BY t.archived_at DESC, t.id DESC LIMIT ? OFFSET ?", board, limit, offset)
}

func (s *Store) ActiveThreads(ctx context.Context, limit int) ([]Thread, error) {
	return s.threads(ctx, "WHERE t.archived_at IS NULL ORDER BY t.bumped_at DESC, t.id DESC LIMIT ?", limit)
}

func (s *Store) posts(ctx context.Context, rest string, args ...any) ([]Post, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+postCols+" FROM posts p"+postJoins+rest, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Post
	for rows.Next() {
		p, err := scanPost(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) Post(ctx context.Context, id int64) (Post, error) {
	return scanPost(s.db.QueryRowContext(ctx, "SELECT "+postCols+" FROM posts p"+postJoins+"WHERE p.id = ?", id))
}

// Replies returns everything after the first post, oldest first.
func (s *Store) Replies(ctx context.Context, thread int64) ([]Post, error) {
	return s.posts(ctx, "WHERE p.thread_id = ?1 AND p.id <> ?1 ORDER BY p.id", thread)
}

// LastReplies returns the newest n replies, oldest first.
func (s *Store) LastReplies(ctx context.Context, thread int64, n int) ([]Post, error) {
	return s.posts(ctx, `WHERE p.id IN (SELECT id FROM posts WHERE thread_id = ?1 AND id <> ?1 ORDER BY id DESC LIMIT ?2) ORDER BY p.id`, thread, n)
}

// NamedPosts and CountNamedPosts back the public profile. Anonymous posts are
// left out for everyone, so a profile can never give them away.
func (s *Store) NamedPosts(ctx context.Context, user int64, limit int) ([]Post, error) {
	return s.posts(ctx, "WHERE p.user_id = ? AND p.anon_number IS NULL ORDER BY p.id DESC LIMIT ?", user, limit)
}

func (s *Store) CountNamedPosts(ctx context.Context, user int64) (n int, err error) {
	err = s.db.QueryRowContext(ctx, "SELECT count(*) FROM posts WHERE user_id = ? AND anon_number IS NULL", user).Scan(&n)
	return
}

// ThreadsOf maps existing post numbers to their threads.
func (s *Store) ThreadsOf(ctx context.Context, ids []int64) (map[int64]int64, error) {
	out := map[int64]int64{}
	for len(ids) > 0 {
		n := min(len(ids), 500)
		list, args := inList(ids[:n])
		ids = ids[n:]
		if err := s.pairs(ctx, func(a, b int64) { out[a] = b }, "SELECT id, thread_id FROM posts WHERE id IN "+list, args...); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Backlinks maps each post of a thread to the posts in it that quote it.
func (s *Store) Backlinks(ctx context.Context, thread int64) (map[int64][]int64, error) {
	out := map[int64][]int64{}
	err := s.pairs(ctx, func(to, from int64) { out[to] = append(out[to], from) }, `SELECT r.to_post, r.from_post FROM post_refs r
		JOIN posts a ON a.id = r.from_post JOIN posts b ON b.id = r.to_post
		WHERE a.thread_id = ?1 AND b.thread_id = ?1 ORDER BY r.from_post`, thread)
	return out, err
}

func (s *Store) pairs(ctx context.Context, add func(a, b int64), q string, args ...any) error {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var a, b int64
		if err := rows.Scan(&a, &b); err != nil {
			return err
		}
		add(a, b)
	}
	return rows.Err()
}

type NewPost struct {
	UserID int64
	Anon   bool
	Body   string
	Image  *media.Image
	// Video replaces Image; Poster is its preview, nil when there is none.
	Video  *video.Video
	Poster *media.Image
}

// CreateThread returns the number of the new thread.
func (s *Store) CreateThread(ctx context.Context, board int64, subject string, np NewPost) (int64, error) {
	return s.create(ctx, np, func(tx *sql.Tx, post int64) (int64, error) {
		now := s.now()
		if _, err := tx.ExecContext(ctx, "INSERT INTO threads (id, board_id, subject, created_at, bumped_at) VALUES (?, ?, ?, ?, ?)",
			post, board, subject, now, now); err != nil {
			return 0, err
		}
		return post, s.archiveOverflow(ctx, tx, board)
	})
}

// CreateReply returns the number of the new post.
func (s *Store) CreateReply(ctx context.Context, thread int64, np NewPost) (int64, error) {
	return s.create(ctx, np, func(tx *sql.Tx, _ int64) (int64, error) {
		var closed bool
		if err := tx.QueryRowContext(ctx, "SELECT locked OR archived_at IS NOT NULL FROM threads WHERE id = ?", thread).Scan(&closed); err != nil {
			return 0, notFound(err)
		}
		if closed {
			return 0, ErrClosed
		}
		_, err := tx.ExecContext(ctx, "UPDATE threads SET bumped_at = ?, rev = rev + 1 WHERE id = ?", s.now(), thread)
		return thread, err
	})
}

func (s *Store) create(ctx context.Context, np NewPost, place func(tx *sql.Tx, post int64) (thread int64, err error)) (id int64, err error) {
	var key string
	up := upload{image: np.Image}
	if np.Image != nil {
		if err := s.Room(int64(len(np.Image.Full.Data))); err != nil {
			return 0, err
		}
	}
	if np.Video != nil {
		up = upload{image: np.Poster, video: np.Video}
		if err := s.Room(np.Video.Size()); err != nil { // the cleaned copy
			return 0, err
		}
	}
	if up != (upload{}) {
		if key, err = s.writeFile(up); err != nil {
			return 0, err
		}
		defer func() {
			if err != nil {
				s.removeFiles(key)
			}
		}()
	}
	err = s.tx(ctx, func(tx *sql.Tx) error {
		var file any
		if key != "" {
			if file, err = insertFile(ctx, tx, key, up); err != nil {
				return err
			}
		}
		// The thread is filled in below; its foreign key is checked on commit.
		res, err := tx.ExecContext(ctx, "INSERT INTO posts (thread_id, user_id, body, file_id, created_at) VALUES (0, ?, ?, ?, ?)",
			np.UserID, np.Body, file, s.now())
		if err != nil {
			return err
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		thread, err := place(tx, id)
		if err != nil {
			return err
		}
		var number any
		if np.Anon {
			if number, err = anonNumber(ctx, tx, thread, np.UserID); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE posts SET thread_id = ?, anon_number = ? WHERE id = ?", thread, number, id); err != nil {
			return err
		}
		for _, ref := range markup.Refs(np.Body) {
			if _, err := tx.ExecContext(ctx, "INSERT INTO post_refs (from_post, to_post) VALUES (?, ?)", id, ref); err != nil {
				return err
			}
		}
		return nil
	})
	return id, err
}

// anonNumber returns the user's number in this thread. Numbers are handed out
// in order of the first anonymous post, so they carry nothing across threads.
func anonNumber(ctx context.Context, tx *sql.Tx, thread, user int64) (n int64, err error) {
	if _, err = tx.ExecContext(ctx, `INSERT INTO thread_anons (thread_id, user_id, number)
		SELECT ?1, ?2, coalesce(max(number), 0) + 1 FROM thread_anons WHERE thread_id = ?1
		ON CONFLICT (thread_id, user_id) DO NOTHING`, thread, user); err != nil {
		return 0, err
	}
	err = tx.QueryRowContext(ctx, "SELECT number FROM thread_anons WHERE thread_id = ? AND user_id = ?", thread, user).Scan(&n)
	return n, err
}

func (s *Store) SetLocked(ctx context.Context, thread int64, locked bool) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var was bool
		if err := tx.QueryRowContext(ctx, "SELECT locked FROM threads WHERE id = ?", thread).Scan(&was); err != nil || was == locked {
			return notFound(err)
		}
		if _, err := tx.ExecContext(ctx, "UPDATE threads SET rev = rev + 1, locked = ? WHERE id = ?", locked, thread); err != nil {
			return err
		}
		if locked {
			return s.recordThread(ctx, tx, ActThreadLock, thread, thread)
		}
		return s.recordThread(ctx, tx, ActThreadUnlock, thread, thread)
	})
}

// recordThread is record about a post or a whole thread. It says nothing of
// authors: a deleted post must not leave its anonymous author behind.
func (s *Store) recordThread(ctx context.Context, tx *sql.Tx, a Action, thread, post int64) error {
	var slug string
	if err := tx.QueryRowContext(ctx, "SELECT b.slug FROM threads t JOIN boards b ON b.id = t.board_id WHERE t.id = ?", thread).Scan(&slug); err != nil {
		return notFound(err)
	}
	return s.record(ctx, tx, a, number(post), slashed(slug), time.Time{})
}

// DeleteThread removes a thread with all its posts and files.
func (s *Store) DeleteThread(ctx context.Context, id int64) error {
	var keys []string
	err := s.tx(ctx, func(tx *sql.Tx) (err error) {
		if err := s.recordThread(ctx, tx, ActThreadDelete, id, id); err != nil {
			return err
		}
		if err := s.dropReports(ctx, tx, "IN (SELECT id FROM posts WHERE thread_id = ?)", id); err != nil {
			return err
		}
		if keys, err = deleteFileRows(ctx, tx, "id IN (SELECT file_id FROM posts WHERE thread_id = ?)", id); err != nil {
			return err
		}
		return must(tx.ExecContext(ctx, "DELETE FROM threads WHERE id = ?", id))
	})
	if err == nil {
		s.removeFiles(keys...)
	}
	return err
}

// DeletePost removes a reply. The first post of a thread with replies is only
// emptied, so that one person cannot take down what the others wrote. It
// reports whether the whole thread is gone.
func (s *Store) DeletePost(ctx context.Context, id int64) (gone bool, err error) {
	var keys []string
	err = s.tx(ctx, func(tx *sql.Tx) (err error) {
		var thread, author int64
		var replies int
		var reported bool
		if err := tx.QueryRowContext(ctx, `SELECT thread_id, coalesce(user_id, 0), (SELECT count(*) - 1 FROM posts x WHERE x.thread_id = p.thread_id),
			EXISTS (SELECT 1 FROM reports r WHERE r.post_id = p.id AND r.closed_at IS NULL) FROM posts p WHERE id = ?`, id).Scan(&thread, &author, &replies, &reported); err != nil {
			return notFound(err)
		}
		// Deleting one's own post is nobody else's business, unless a moderator
		// gets rid of a report that way.
		if by := actor(ctx); by != nil && (by.ID != author || reported && by.IsMod()) {
			if err := s.recordThread(ctx, tx, ActPostDelete, thread, id); err != nil {
				return err
			}
		}
		if err := s.dropReports(ctx, tx, "= ?", id); err != nil {
			return err
		}
		if keys, err = deleteFileRows(ctx, tx, "id = (SELECT file_id FROM posts WHERE id = ?)", id); err != nil {
			return err
		}
		if err := touch(ctx, tx, thread); err != nil {
			return err
		}
		if thread != id {
			return must(tx.ExecContext(ctx, "DELETE FROM posts WHERE id = ?", id))
		}
		if gone = replies == 0; gone {
			return must(tx.ExecContext(ctx, "DELETE FROM threads WHERE id = ?", id))
		}
		for _, q := range []string{
			"UPDATE posts SET body = '', user_id = NULL, deleted = 1 WHERE id = ?",
			"UPDATE threads SET subject = '' WHERE id = ?",
			"DELETE FROM post_refs WHERE from_post = ?",
			"DELETE FROM post_reactions WHERE post_id = ?",
		} {
			if _, err := tx.ExecContext(ctx, q, id); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		s.removeFiles(keys...)
	}
	return gone, err
}

// MaxSlug is the longest address of a board.
const MaxSlug = 12

// ValidSlug reports whether s can be used as a board address.
func ValidSlug(s string) bool {
	return s != "" && len(s) <= MaxSlug && strings.Trim(s, "abcdefghijklmnopqrstuvwxyz0123456789") == ""
}
