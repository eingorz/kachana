package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"maps"
	"slices"

	"github.com/eingorz/kachana/internal/media"
)

// Asset describes one thing an admin uploaded to change the look of the
// instance. The zero value means the default.
type Asset struct {
	Version       string // changes with the content
	Width, Height int
	Outline       bool // painted in the colour of the text
}

func (a Asset) Set() bool { return a.Version != "" }

// Brand is the uploaded part of the look.
type Brand struct {
	Logo, Mascot, CSS Asset
	Icon, Badge       Asset // Badge is missing when the icon has no transparency
}

func (b *Brand) assets() map[string]*Asset {
	return map[string]*Asset{"logo": &b.Logo, "mascot": &b.Mascot, "css": &b.CSS, "icon-192": &b.Icon, "badge-96": &b.Badge}
}

// Kinds of the look an admin can change.
const (
	BrandLogo   = "logo"
	BrandMascot = "mascot"
	BrandIcon   = "icon"
	BrandCSS    = "css"
)

func (s *Store) brand(ctx context.Context) (Brand, error) {
	var b Brand
	at := b.assets()
	rows, err := s.db.QueryContext(ctx, "SELECT name, version, width, height, outline FROM brand")
	if err != nil {
		return b, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var a Asset
		if err := rows.Scan(&name, &a.Version, &a.Width, &a.Height, &a.Outline); err != nil {
			return b, err
		}
		if p := at[name]; p != nil {
			*p = a
		}
	}
	return b, rows.Err()
}

// SetBrand replaces everything of one kind; no files bring the default back.
// Files of an icon are named after their size, others after the kind.
func (s *Store) SetBrand(ctx context.Context, kind string, files map[string]media.File, outline bool) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		old := "name = ?"
		if kind == BrandIcon {
			old = "name NOT IN ('logo', 'mascot', 'css') AND ? <> ''"
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM brand WHERE "+old, kind); err != nil {
			return err
		}
		// All files of one kind share the version.
		hash := sha256.New()
		for _, name := range slices.Sorted(maps.Keys(files)) {
			hash.Write(files[name].Data)
		}
		version := hex.EncodeToString(hash.Sum(nil)[:6])
		for name, f := range files {
			if _, err := tx.ExecContext(ctx, "INSERT INTO brand (name, version, mime, width, height, outline, data) VALUES (?, ?, ?, ?, ?, ?, ?)",
				name, version, f.Mime, f.Width, f.Height, outline, f.Data); err != nil {
				return err
			}
		}
		return nil
	})
}

// BrandFile returns the content of a file, its type and version.
func (s *Store) BrandFile(ctx context.Context, name string) (data []byte, mime, version string, err error) {
	err = notFound(s.db.QueryRowContext(ctx, "SELECT data, mime, version FROM brand WHERE name = ?", name).Scan(&data, &mime, &version))
	return
}

func (s *Store) setFlag(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, "INSERT OR REPLACE INTO settings (key, value) VALUES (?, ?)", key, value)
	return err
}

func off(v bool) string {
	if v {
		return "1"
	}
	return ""
}

func (s *Store) SetMascotOff(ctx context.Context, v bool) error {
	return s.setFlag(ctx, "mascot_off", off(v))
}

// SetCSSOff turns the uploaded stylesheet off without deleting it.
func (s *Store) SetCSSOff(ctx context.Context, v bool) error {
	return s.setFlag(ctx, "css_off", off(v))
}

// SetSetup remembers the step of the first setup to continue with; "" ends it.
func (s *Store) SetSetup(ctx context.Context, step string) error {
	return s.setFlag(ctx, "setup", step)
}

// AddBoards creates categories with their boards, all or nothing.
func (s *Store) AddBoards(ctx context.Context, cats []Category) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		for i, c := range cats {
			res, err := tx.ExecContext(ctx, "INSERT INTO categories (name, position) VALUES (?, ?)", c.Name, i)
			if err != nil {
				return err
			}
			id, err := res.LastInsertId()
			if err != nil {
				return err
			}
			for j, b := range c.Boards {
				res, err := tx.ExecContext(ctx, `INSERT INTO boards (slug, name, description, category_id, position, thread_limit)
					VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (slug) DO NOTHING`, b.Slug, b.Name, b.Description, id, j, b.ThreadLimit)
				if err != nil {
					return err
				}
				if n, err := res.RowsAffected(); err != nil || n == 0 {
					return ErrNameTaken
				}
			}
		}
		return nil
	})
}
