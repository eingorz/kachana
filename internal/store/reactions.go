package store

import (
	"bytes"
	"context"
	"database/sql"
	"embed"
	"image/png"
	"io/fs"
	"path"
	"strings"

	"github.com/eingorz/kachana/internal/media"
)

// The set a new instance starts with, in the order of the file names. The PNGs
// are drawn from the SVGs next to them.
//
//go:generate sh -c "cd reactions && for f in *.svg; do rsvg-convert -w 128 -h 128 -o ${f%.svg}.png $f; done"
//go:embed reactions/*.png
var defaultReactions embed.FS

type Reaction struct {
	ID       int64
	Name     string
	Key      string // of the image
	Position int
	Retired  bool
}

// ReactionCount says how many people used a reaction on one post.
type ReactionCount struct {
	Reaction
	Count int
	Mine  bool
}

// seedReactions adds the default set, once in the life of an instance.
func (s *Store) seedReactions(ctx context.Context) (err error) {
	var written []string
	defer func() {
		if err != nil {
			s.removeFiles(written...)
		}
	}()
	return s.tx(ctx, func(tx *sql.Tx) error {
		if res, err := tx.ExecContext(ctx, "INSERT INTO settings (key, value) VALUES ('reactions_seeded', '1') ON CONFLICT DO NOTHING"); err != nil {
			return err
		} else if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err
		}
		names, err := fs.Glob(defaultReactions, "reactions/*.png")
		if err != nil {
			return err
		}
		for i, n := range names {
			b, err := defaultReactions.ReadFile(n)
			if err != nil {
				return err
			}
			cfg, err := png.DecodeConfig(bytes.NewReader(b))
			if err != nil {
				return err
			}
			f := media.File{Data: b, Mime: "image/png", Width: cfg.Width, Height: cfg.Height}
			key, err := s.writeFile(upload{image: &media.Image{Full: f, Thumb: f}})
			if err != nil {
				return err
			}
			written = append(written, key)
			_, name, _ := strings.Cut(strings.TrimSuffix(path.Base(n), ".png"), "-")
			if err := insertReaction(ctx, tx, name, i, key, &media.Image{Full: f, Thumb: f}); err != nil {
				return err
			}
		}
		return nil
	})
}

func insertReaction(ctx context.Context, tx *sql.Tx, name string, position int, key string, im *media.Image) error {
	file, err := insertFile(ctx, tx, key, upload{image: im})
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, "INSERT INTO reactions (name, file_id, position) VALUES (?, ?, ?) ON CONFLICT (name) DO NOTHING", name, file, position)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return ErrNameTaken
	}
	return nil
}

// Reactions lists all of them, retired ones last.
func (s *Store) Reactions(ctx context.Context) ([]Reaction, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT r.id, r.name, f.key, r.position, r.retired
		FROM reactions r JOIN files f ON f.id = r.file_id ORDER BY r.retired, r.position, r.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Reaction
	for rows.Next() {
		var r Reaction
		if err := rows.Scan(&r.ID, &r.Name, &r.Key, &r.Position, &r.Retired); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) AddReaction(ctx context.Context, name string, position int, im *media.Image) error {
	key, err := s.writeFile(upload{image: im})
	if err != nil {
		return err
	}
	err = s.tx(ctx, func(tx *sql.Tx) error { return insertReaction(ctx, tx, name, position, key, im) })
	if err != nil {
		s.removeFiles(key)
	}
	return err
}

// SaveReaction changes everything but the image.
func (s *Store) SaveReaction(ctx context.Context, r Reaction) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM reactions WHERE name = ? AND id <> ?", r.Name, r.ID).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrNameTaken
		}
		return must(tx.ExecContext(ctx, "UPDATE reactions SET name = ?, position = ?, retired = ? WHERE id = ?", r.Name, r.Position, r.Retired, r.ID))
	})
}

// React adds or removes a reaction of one user; repeating it changes nothing.
// A retired reaction can only be removed.
func (s *Store) React(ctx context.Context, post, user, reaction int64, on bool) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var thread int64
		if err := tx.QueryRowContext(ctx, "SELECT thread_id FROM posts WHERE id = ? AND deleted = 0", post).Scan(&thread); err != nil {
			return notFound(err)
		}
		if err := touch(ctx, tx, thread); err != nil {
			return err
		}
		if !on {
			_, err := tx.ExecContext(ctx, "DELETE FROM post_reactions WHERE post_id = ? AND user_id = ? AND reaction_id = ?", post, user, reaction)
			return err
		}
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT 1 FROM reactions WHERE id = ? AND retired = 0", reaction).Scan(&n); err != nil {
			return notFound(err)
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO post_reactions (post_id, user_id, reaction_id) VALUES (?, ?, ?) ON CONFLICT DO NOTHING", post, user, reaction)
		return err
	})
}

// PostReactions counts reactions by post, in the order set by the admin. The
// order and the numbers say nothing about who reacted and when.
func (s *Store) PostReactions(ctx context.Context, viewer int64, posts []int64) (map[int64][]ReactionCount, error) {
	out := map[int64][]ReactionCount{}
	for len(posts) > 0 {
		n := min(len(posts), 500)
		list, args := inList(posts[:n])
		posts = posts[n:]
		rows, err := s.db.QueryContext(ctx, `SELECT x.post_id, r.id, r.name, f.key, r.position, r.retired, count(*), max(x.user_id = ?)
			FROM post_reactions x JOIN reactions r ON r.id = x.reaction_id JOIN files f ON f.id = r.file_id
			WHERE x.post_id IN `+list+` GROUP BY x.post_id, r.id ORDER BY r.position, r.id`, append([]any{viewer}, args...)...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var post int64
			var c ReactionCount
			if err := rows.Scan(&post, &c.ID, &c.Name, &c.Key, &c.Position, &c.Retired, &c.Count, &c.Mine); err != nil {
				return nil, err
			}
			out[post] = append(out[post], c)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}
