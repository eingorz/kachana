package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"image/png"
	"io/fs"
	"path"
	"strings"
	"time"

	"github.com/eingorz/kachana/internal/media"
)

// The set a new instance starts with, in the order of the file names. The PNGs
// are drawn from the SVGs next to them.
//
//go:generate sh -c "cd reactions && for f in *.svg; do rsvg-convert -w 128 -h 128 -o ${f%.svg}.png $f; done"
//go:embed reactions/*.png
var defaultReactions embed.FS

// oldReactions are the SHA-256 sums of the images an instance used to start
// with, by the name of the reaction. They looked like ordinary emoji.
var oldReactions = map[string]string{
	"kachna": "fe3a41ea377965b4d51f202b938b88d2f08f33d7ed3644cf446671d18a324f24",
	"smich":  "3dc37b0aedae31d17a2ba59402b771ad0a09ccd7c2ae50808227975895f04559",
	"smutek": "6ca663c2b10fced5569dce1a9159d9d2c5d4b4258e67107e8f08a025c23dce97",
	"sok":    "725bd3b5fdcc68248033ca4782f3507abf6dffc10a7f6ba450ff6cabc70d6c26",
	"srdce":  "f21bee84ddf36319d9f4a3f32965fbdab3b62429fe50db90dd1c0de13a1ceec0",
	"jo":     "e13d01088ae28aef06c2f48b5b2e0a155eace2f8fc47d9cdaccdc10ba3a769be",
	"ne":     "9f5fde035c626ee9599ada63987b34233c7720b659690a4faaf9e625c5c17545",
	"rizek":  "3f54be662d8469a8b77b83f04b89ca0e73920b56e8b2f83d5d13b7c580341b7a",
}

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

// defaultReaction loads the image called name, or returns nil.
func defaultReaction(name string) (*media.Image, error) {
	names, err := fs.Glob(defaultReactions, "reactions/*-"+name+".png")
	if err != nil || len(names) == 0 {
		return nil, err
	}
	b, err := defaultReactions.ReadFile(names[0])
	if err != nil {
		return nil, err
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	f := media.File{Data: b, Mime: "image/png", Width: cfg.Width, Height: cfg.Height}
	return &media.Image{Full: f, Thumb: f}, nil
}

// once runs fn in the transaction the first time it is called with this mark in
// the life of an instance.
func once(ctx context.Context, tx *sql.Tx, mark string, fn func() error) error {
	res, err := tx.ExecContext(ctx, "INSERT INTO settings (key, value) VALUES (?, '1') ON CONFLICT DO NOTHING", mark)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err
	}
	return fn()
}

// seedReactions gives a new instance the default set and an older one the new
// images of it, each once.
func (s *Store) seedReactions(ctx context.Context) error {
	var written, replaced []string
	err := s.tx(ctx, func(tx *sql.Tx) error {
		write := func(name string) (string, *media.Image, error) {
			im, err := defaultReaction(name)
			if err != nil || im == nil {
				return "", nil, err
			}
			key, err := s.writeFile(upload{image: im})
			if err == nil {
				written = append(written, key)
			}
			return key, im, err
		}
		if err := once(ctx, tx, "reactions_seeded", func() error {
			names, err := fs.Glob(defaultReactions, "reactions/*.png")
			if err != nil {
				return err
			}
			for i, n := range names {
				_, name, _ := strings.Cut(strings.TrimSuffix(path.Base(n), ".png"), "-")
				key, im, err := write(name)
				if err != nil {
					return err
				}
				if err := insertReaction(ctx, tx, name, i, key, im); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}
		return once(ctx, tx, "reactions_redrawn", func() error {
			for name, sum := range oldReactions {
				var id, file int64
				var key string
				err := tx.QueryRowContext(ctx, "SELECT r.id, f.id, f.key FROM reactions r JOIN files f ON f.id = r.file_id WHERE r.name = ?", name).Scan(&id, &file, &key)
				if errors.Is(err, sql.ErrNoRows) {
					continue // renamed by the admin
				}
				if err != nil {
					return err
				}
				// Only an image nobody has touched. One that cannot be read is
				// left alone too, it is no reason not to start.
				old, err := fileName(key, false)
				if err != nil {
					continue
				}
				if b, err := s.uploads.ReadFile(old); err != nil || fmt.Sprintf("%x", sha256.Sum256(b)) != sum {
					continue
				}
				fresh, im, err := write(name)
				if err != nil {
					return err
				}
				if im == nil {
					continue
				}
				next, err := insertFile(ctx, tx, fresh, upload{image: im})
				if err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, "UPDATE reactions SET file_id = ? WHERE id = ?", next, id); err != nil {
					return err
				}
				keys, err := deleteFileRows(ctx, tx, "id = ?", file)
				if err != nil {
					return err
				}
				replaced = append(replaced, keys...)
			}
			return nil
		})
	})
	if err != nil {
		s.removeFiles(written...)
		return err
	}
	s.removeFiles(replaced...)
	return nil
}

// SamePlace as a position leaves a reaction where it is and puts a new one to
// the end.
const SamePlace = -1

func insertReaction(ctx context.Context, tx *sql.Tx, name string, position int, key string, im *media.Image) error {
	file, err := insertFile(ctx, tx, key, upload{image: im})
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO reactions (name, file_id, position)
		VALUES (?1, ?2, iif(?3 < 0, (SELECT coalesce(max(position) + 1, 0) FROM reactions), ?3)) ON CONFLICT (name) DO NOTHING`, name, file, position)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return ErrNameTaken
	}
	return nil
}

// Reactions lists all of them, retired ones last.
func (s *Store) Reactions(ctx context.Context) ([]Reaction, error) { return reactions(ctx, s.db) }

func reactions(ctx context.Context, db querier) ([]Reaction, error) {
	rows, err := db.QueryContext(ctx, `SELECT r.id, r.name, f.key, r.position, r.retired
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
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if err := insertReaction(ctx, tx, name, position, key, im); err != nil {
			return err
		}
		return s.record(ctx, tx, ActReactionNew, ":"+name+":", "", time.Time{})
	})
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
		was := Reaction{ID: r.ID, Key: r.Key}
		if err := tx.QueryRowContext(ctx, "SELECT name, position, retired FROM reactions WHERE id = ?", r.ID).Scan(&was.Name, &was.Position, &was.Retired); err != nil {
			return notFound(err)
		}
		if r.Position == SamePlace {
			r.Position = was.Position
		}
		if was == r {
			return nil
		}
		if _, err := tx.ExecContext(ctx, "UPDATE reactions SET name = ?, position = ?, retired = ? WHERE id = ?", r.Name, r.Position, r.Retired, r.ID); err != nil {
			return err
		}
		return s.record(ctx, tx, ActReactionEdit, ":"+r.Name+":", renamed(":"+was.Name+":", ":"+r.Name+":"), time.Time{})
	})
}

// ReactionChange adds a reaction, or changes the one with the ID.
type ReactionChange struct {
	Reaction
	Image *media.Image // nil leaves the one that is there
}

// ChangeReactions makes all changes or none. What people used stays with their
// posts, also when the image is replaced.
func (s *Store) ChangeReactions(ctx context.Context, list []ReactionChange) (err error) {
	var written, old []string
	defer func() {
		if err != nil {
			s.removeFiles(written...)
		} else {
			s.removeFiles(old...)
		}
	}()
	keys := make([]string, len(list))
	for i, c := range list {
		if c.Image == nil {
			continue
		}
		if keys[i], err = s.writeFile(upload{image: c.Image}); err != nil {
			return err
		}
		written = append(written, keys[i])
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		added, replaced := 0, 0
		for i, c := range list {
			if c.ID == 0 {
				if err := insertReaction(ctx, tx, c.Name, c.Position, keys[i], c.Image); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, "UPDATE reactions SET retired = ? WHERE name = ?", c.Retired, c.Name); err != nil {
					return err
				}
				added++
				continue
			}
			var file int64
			if err := tx.QueryRowContext(ctx, "SELECT file_id FROM reactions WHERE id = ?", c.ID).Scan(&file); err != nil {
				return notFound(err)
			}
			if _, err := tx.ExecContext(ctx, "UPDATE reactions SET position = ?, retired = ? WHERE id = ?", c.Position, c.Retired, c.ID); err != nil {
				return err
			}
			if c.Image != nil {
				next, err := insertFile(ctx, tx, keys[i], upload{image: c.Image})
				if err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, "UPDATE reactions SET file_id = ? WHERE id = ?", next, c.ID); err != nil {
					return err
				}
				gone, err := deleteFileRows(ctx, tx, "id = ?", file)
				if err != nil {
					return err
				}
				old = append(old, gone...)
			}
			replaced++
		}
		return s.record(ctx, tx, ActReactionImport, "", fmt.Sprintf("%d %d", added, replaced), time.Time{})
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
		// Open pages look again only when something is different.
		changed := func(res sql.Result, err error) error {
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err != nil || n == 0 {
				return err
			}
			return touch(ctx, tx, thread)
		}
		if !on {
			return changed(tx.ExecContext(ctx, "DELETE FROM post_reactions WHERE post_id = ? AND user_id = ? AND reaction_id = ?", post, user, reaction))
		}
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT 1 FROM reactions WHERE id = ? AND retired = 0", reaction).Scan(&n); err != nil {
			return notFound(err)
		}
		return changed(tx.ExecContext(ctx, "INSERT INTO post_reactions (post_id, user_id, reaction_id) VALUES (?, ?, ?) ON CONFLICT DO NOTHING", post, user, reaction))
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
