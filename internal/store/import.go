package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"

	"github.com/eingorz/kachana/internal/auth"
	"github.com/eingorz/kachana/internal/bordimport"
	"github.com/eingorz/kachana/internal/media"
)

// AvatarSide is the size avatars are stored in.
const AvatarSide = 192

// Import is the instance as the target of an import from BORD.
func (s *Store) Import() bordimport.Target { return importTarget{s} }

type importTarget struct{ s *Store }

func (t importTarget) View(ctx context.Context, fn func(bordimport.Reader) error) error {
	return t.s.tx(ctx, func(tx *sql.Tx) error { return fn(&importTx{s: t.s, tx: tx}) })
}

func (t importTarget) Update(ctx context.Context, fn func(bordimport.Tx) error) error {
	it := &importTx{s: t.s}
	done := false
	defer func() {
		if !done {
			t.s.removeFiles(it.written...)
		}
	}()
	err := t.s.tx(ctx, func(tx *sql.Tx) error {
		it.tx = tx
		if err := fn(it); err != nil {
			return err
		}
		return it.archive(ctx)
	})
	done = err == nil
	return err
}

type importTx struct {
	s       *Store
	tx      *sql.Tx
	written []string // keys of files on disk
}

func (t *importTx) find(ctx context.Context, q string, args ...any) (id int64, ok bool, err error) {
	err = t.tx.QueryRowContext(ctx, q, args...).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return id, err == nil, err
}

func (t *importTx) exec(ctx context.Context, q string, args ...any) (int64, error) {
	res, err := t.tx.ExecContext(ctx, q, args...)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func nullID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

func (t *importTx) archive(ctx context.Context) error {
	rows, err := t.tx.QueryContext(ctx, "SELECT id FROM boards")
	if err != nil {
		return err
	}
	defer rows.Close()
	var boards []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		boards = append(boards, id)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, b := range boards {
		if err := t.s.archiveOverflow(ctx, t.tx, b); err != nil {
			return err
		}
	}
	return nil
}

func (t *importTx) Lookup(ctx context.Context, kind bordimport.Kind, key string) (int64, bool, error) {
	q := "SELECT id FROM import_log WHERE kind = ? AND key = ?"
	switch kind {
	case bordimport.KindCategory:
		q += " AND id IN (SELECT id FROM categories)"
	case bordimport.KindBoard:
		q += " AND id IN (SELECT id FROM boards)"
	}
	return t.find(ctx, q, string(kind), key)
}

func (t *importTx) Remember(ctx context.Context, kind bordimport.Kind, key string, id int64) error {
	_, err := t.exec(ctx, "INSERT INTO import_log (kind, key, id) VALUES (?, ?, ?) ON CONFLICT DO UPDATE SET id = excluded.id", string(kind), key, id)
	return err
}

func (t *importTx) CategoryByName(ctx context.Context, name string) (int64, bool, error) {
	return t.find(ctx, "SELECT id FROM categories WHERE name = ? ORDER BY id LIMIT 1", name)
}

func (t *importTx) BoardBySlug(ctx context.Context, slug string) (int64, bool, error) {
	return t.find(ctx, "SELECT id FROM boards WHERE slug = ?", slug)
}

func (t *importTx) UserByName(ctx context.Context, name string) (int64, bool, error) {
	return t.find(ctx, "SELECT id FROM users WHERE name_key = ?", nameKey(name))
}

func (t *importTx) PostExists(ctx context.Context, n int64) (bool, error) {
	_, ok, err := t.find(ctx, "SELECT id FROM posts WHERE id = ?", n)
	return ok, err
}

func (t *importTx) AddCategory(ctx context.Context, c bordimport.Category) (int64, error) {
	return t.exec(ctx, "INSERT INTO categories (name, position) VALUES (?, ?)", c.Name, c.Position)
}

func (t *importTx) AddBoard(ctx context.Context, b bordimport.Board, category int64) (int64, error) {
	return t.exec(ctx, "INSERT INTO boards (slug, name, category_id) VALUES (?, ?, ?)", b.Slug, b.Name, category)
}

func (t *importTx) AddUser(ctx context.Context, u bordimport.User, avatar int64) (int64, error) {
	created := t.s.now()
	if !u.CreatedAt.IsZero() {
		created = u.CreatedAt.Unix()
	}
	return t.exec(ctx, `INSERT INTO users (name, name_key, role, bio, avatar_file_id, post_anon, created_at, banned)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, u.Name, nameKey(u.Name), string(u.Role), u.Bio, nullID(avatar), u.PostAnon, created, u.Banned)
}

func (t *importTx) AddThread(ctx context.Context, th bordimport.Thread, board int64) error {
	_, err := t.exec(ctx, "INSERT INTO threads (id, board_id, created_at, bumped_at) VALUES (?, ?, ?, ?)",
		th.Number, board, th.CreatedAt.Unix(), th.BumpedAt.Unix())
	return err
}

// An anonymous post has both user_id and anon_number NULL: nobody knows the
// author, so no number may suggest which posts belong together.
func (t *importTx) AddPost(ctx context.Context, p bordimport.Post, author, file int64) error {
	if _, err := t.exec(ctx, "INSERT INTO posts (id, thread_id, user_id, body, file_id, created_at) VALUES (?, ?, ?, ?, ?, ?)",
		p.Number, p.Thread, nullID(author), p.Body, nullID(file), p.CreatedAt.Unix()); err != nil {
		return err
	}
	for _, r := range p.Refs {
		if _, err := t.exec(ctx, "INSERT INTO post_refs (from_post, to_post) VALUES (?, ?)", p.Number, r); err != nil {
			return err
		}
	}
	_, err := t.exec(ctx, "UPDATE threads SET bumped_at = max(bumped_at, ?) WHERE id = ?", p.CreatedAt.Unix(), p.Thread)
	return err
}

// file re-encodes the file the same way as an upload and writes it to disk.
func (t *importTx) file(f bordimport.File) (string, *media.Image, error) {
	r, err := f.Open()
	if err != nil {
		return "", nil, err
	}
	defer r.Close()
	data, err := io.ReadAll(io.LimitReader(r, media.MaxBytes+1))
	if err != nil {
		return "", nil, err
	}
	var im *media.Image
	if f.Avatar {
		im, err = media.Square(data, AvatarSide)
	} else {
		im, err = media.Process(data)
	}
	if err != nil {
		return "", nil, fmt.Errorf("%w: %w", bordimport.ErrBadFile, err)
	}
	key, err := t.s.writeFile(im)
	if err != nil {
		return "", nil, err
	}
	t.written = append(t.written, key)
	return key, im, nil
}

func (t *importTx) AddFile(ctx context.Context, f bordimport.File) (int64, error) {
	if f.Open == nil {
		return t.exec(ctx, "INSERT INTO files (key, mime, thumb_mime, size, width, height, missing) VALUES (?, '', '', 0, 0, 0, 1)", auth.Token())
	}
	key, im, err := t.file(f)
	if err != nil {
		return 0, err
	}
	return insertFile(ctx, t.tx, key, im)
}

func (t *importTx) FillFile(ctx context.Context, id int64, f bordimport.File) error {
	if _, ok, err := t.find(ctx, "SELECT id FROM files WHERE id = ? AND missing = 1", id); err != nil || !ok {
		return err
	}
	key, im, err := t.file(f)
	if err != nil {
		return err
	}
	_, err = t.exec(ctx, "UPDATE files SET key = ?, mime = ?, thumb_mime = ?, size = ?, width = ?, height = ?, missing = 0 WHERE id = ?",
		key, im.Full.Mime, im.Thumb.Mime, len(im.Full.Data), im.Full.Width, im.Full.Height, id)
	return err
}

func (t *importTx) ReservePosts(ctx context.Context, next int64) error {
	if _, err := t.exec(ctx, "INSERT INTO sqlite_sequence (name, seq) SELECT 'posts', 0 WHERE NOT EXISTS (SELECT 1 FROM sqlite_sequence WHERE name = 'posts')"); err != nil {
		return err
	}
	_, err := t.exec(ctx, "UPDATE sqlite_sequence SET seq = max(seq, ?) WHERE name = 'posts'", next-1)
	return err
}
