package store

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"

	"github.com/eingorz/kachana/internal/auth"
	"github.com/eingorz/kachana/internal/bordimport"
	"github.com/eingorz/kachana/internal/media"
	"github.com/eingorz/kachana/internal/video"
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

// file cleans the file the same way as an upload and writes it to disk.
func (t *importTx) file(f bordimport.File) (string, upload, error) {
	r, err := f.Open()
	if err != nil {
		return "", upload{}, err
	}
	defer r.Close()
	in := bufio.NewReader(r)
	head, err := in.Peek(video.HeadSize)
	if err != nil && err != io.EOF {
		return "", upload{}, err
	}
	var up upload
	if !f.Avatar && video.Is(head) {
		tmp, err := t.s.TempFile()
		if err != nil {
			return "", up, err
		}
		defer tmp.Close()
		n, err := io.Copy(tmp, in)
		if err != nil {
			return "", up, err
		}
		// It was good enough for the old board, so only the format matters and
		// not the size limit for new uploads. Nobody can make a preview here.
		up.video, err = video.Process(tmp, n, max(n, 1))
		var bad *video.Error
		if errors.As(err, &bad) {
			return "", up, fmt.Errorf("%w: %w", bordimport.ErrBadFile, err)
		} else if err != nil {
			return "", up, err
		}
		return t.save(up)
	}
	data, err := io.ReadAll(io.LimitReader(in, media.MaxBytes+1))
	if err != nil {
		return "", up, err
	}
	if f.Avatar {
		up.image, err = media.Square(bytes.NewReader(data), AvatarSide, nil)
	} else {
		up.image, err = media.Process(bytes.NewReader(data))
	}
	if err != nil {
		return "", up, fmt.Errorf("%w: %w", bordimport.ErrBadFile, err)
	}
	return t.save(up)
}

func (t *importTx) save(up upload) (string, upload, error) {
	key, err := t.s.writeFile(up)
	if err == nil {
		t.written = append(t.written, key)
	}
	return key, up, err
}

func (t *importTx) AddFile(ctx context.Context, f bordimport.File) (int64, error) {
	if f.Open == nil {
		return t.exec(ctx, "INSERT INTO files (key, mime, thumb_mime, size, width, height, missing) VALUES (?, '', '', 0, 0, 0, 1)", auth.Token())
	}
	key, up, err := t.file(f)
	if err != nil {
		return 0, err
	}
	return insertFile(ctx, t.tx, key, up)
}

func (t *importTx) FillFile(ctx context.Context, id int64, f bordimport.File) error {
	if _, ok, err := t.find(ctx, "SELECT id FROM files WHERE id = ? AND missing = 1", id); err != nil || !ok {
		return err
	}
	key, up, err := t.file(f)
	if err != nil {
		return err
	}
	_, err = t.exec(ctx, "UPDATE files SET key = ?, mime = ?, thumb_mime = ?, size = ?, width = ?, height = ?, duration = ?, missing = 0 WHERE id = ?",
		append(append([]any{key}, up.columns()...), id)...)
	return err
}

func (t *importTx) ReservePosts(ctx context.Context, next int64) error {
	if _, err := t.exec(ctx, "INSERT INTO sqlite_sequence (name, seq) SELECT 'posts', 0 WHERE NOT EXISTS (SELECT 1 FROM sqlite_sequence WHERE name = 'posts')"); err != nil {
		return err
	}
	_, err := t.exec(ctx, "UPDATE sqlite_sequence SET seq = max(seq, ?) WHERE name = 'posts'", next-1)
	return err
}
