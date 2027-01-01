package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/eingorz/kachana/internal/media"
)

// Asset describes one thing an admin uploaded to change the look of the
// instance. The zero value means the default.
type Asset struct {
	Version       string // changes with the content
	Width, Height int
	Paint
}

// Paint says how an uploaded picture follows the theme. The zero value shows it
// as it is.
type Paint struct {
	Outline bool   // painted in the colour of the text
	Invert  string // the theme with colours turned over: "dark", "light" or ""
	Chosen  bool   // the admin chose the theme in Invert, not the picture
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
	rows, err := s.db.QueryContext(ctx, "SELECT name, version, width, height, outline, invert, invert_chosen FROM brand")
	if err != nil {
		return b, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var a Asset
		if err := rows.Scan(&name, &a.Version, &a.Width, &a.Height, &a.Outline, &a.Invert, &a.Chosen); err != nil {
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
func (s *Store) SetBrand(ctx context.Context, kind string, files map[string]media.File, paint Paint) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		old := "name = ?"
		if kind == BrandIcon {
			old = "name NOT IN ('logo', 'mascot', 'css') AND ? <> ''"
		}
		var was, version string
		var wasPaint Paint
		err := tx.QueryRowContext(ctx, "SELECT version, outline, invert, invert_chosen FROM brand WHERE "+old+" LIMIT 1", kind).
			Scan(&was, &wasPaint.Outline, &wasPaint.Invert, &wasPaint.Chosen)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM brand WHERE "+old, kind); err != nil {
			return err
		}
		// All files of one kind share the version.
		hash := sha256.New()
		for _, name := range slices.Sorted(maps.Keys(files)) {
			hash.Write(files[name].Data)
		}
		if len(files) == 0 {
			paint = Paint{}
		} else {
			version = hex.EncodeToString(hash.Sum(nil)[:6])
		}
		for name, f := range files {
			if _, err := tx.ExecContext(ctx, `INSERT INTO brand (name, version, mime, width, height, outline, invert, invert_chosen, data)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, name, version, f.Mime, f.Width, f.Height, paint.Outline, paint.Invert, paint.Chosen, f.Data); err != nil {
				return err
			}
		}
		if was == version && wasPaint == paint {
			return nil
		}
		return s.record(ctx, tx, map[string]Action{BrandLogo: ActBrandLogo, BrandMascot: ActBrandMascot, BrandIcon: ActBrandIcon, BrandCSS: ActBrandCSS}[kind], "", "", time.Time{})
	})
}

// BrandFile returns the content of a file, its type and version.
func (s *Store) BrandFile(ctx context.Context, name string) (data []byte, mime, version string, err error) {
	err = notFound(s.db.QueryRowContext(ctx, "SELECT data, mime, version FROM brand WHERE name = ?", name).Scan(&data, &mime, &version))
	return
}

// turnOff keeps a switch in the settings and logs when it moves.
func (s *Store) turnOff(ctx context.Context, key string, v bool, on, off Action) error {
	value, act := "", on
	if v {
		value, act = "1", off
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		var was string
		err := tx.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = ?", key).Scan(&was)
		if err != nil && !errors.Is(err, sql.ErrNoRows) || was == value {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO settings (key, value) VALUES (?, ?)", key, value); err != nil {
			return err
		}
		return s.record(ctx, tx, act, "", "", time.Time{})
	})
}

func (s *Store) SetMascotOff(ctx context.Context, v bool) error {
	return s.turnOff(ctx, "mascot_off", v, ActMascotOn, ActMascotOff)
}

// SetLogoText writes a text in place of the logo, or stops using it. An uploaded
// logo and the text itself stay for the next time.
func (s *Store) SetLogoText(ctx context.Context, text string, on bool) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		was := map[string]string{}
		rows, err := tx.QueryContext(ctx, "SELECT key, value FROM settings WHERE key IN ('logo_text', 'logo_as_text')")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var k, v string
			if err := rows.Scan(&k, &v); err != nil {
				return err
			}
			was[k] = v
		}
		if err := rows.Err(); err != nil {
			return err
		}
		use, act, note := "", ActLogoTextOff, ""
		if on {
			use, act, note = "1", ActLogoText, text
		}
		if was["logo_text"] == text && was["logo_as_text"] == use {
			return nil
		}
		for k, v := range map[string]string{"logo_text": text, "logo_as_text": use} {
			if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO settings (key, value) VALUES (?, ?)", k, v); err != nil {
				return err
			}
		}
		if !on && was["logo_as_text"] == "" {
			return nil // nobody sees a difference
		}
		return s.record(ctx, tx, act, "", note, time.Time{})
	})
}

// SetCSSOff turns the uploaded stylesheet off without deleting it.
func (s *Store) SetCSSOff(ctx context.Context, v bool) error {
	return s.turnOff(ctx, "css_off", v, ActCSSOn, ActCSSOff)
}

// SetSetup remembers the step of the first setup to continue with; "" ends it.
func (s *Store) SetSetup(ctx context.Context, step string) error {
	_, err := s.db.ExecContext(ctx, "INSERT OR REPLACE INTO settings (key, value) VALUES ('setup', ?)", step)
	return err
}

// AddBoards creates categories with their boards, all or nothing.
func (s *Store) AddBoards(ctx context.Context, cats []Category) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		for _, c := range cats {
			res, err := tx.ExecContext(ctx, "INSERT INTO categories (name, position) SELECT ?, coalesce(max(position) + 1, 0) FROM categories", c.Name)
			if err != nil {
				return err
			}
			id, err := res.LastInsertId()
			if err != nil {
				return err
			}
			if err := s.record(ctx, tx, ActCategoryNew, c.Name, "", time.Time{}); err != nil {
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
				if err := s.record(ctx, tx, ActBoardNew, slashed(b.Slug), "", time.Time{}); err != nil {
					return err
				}
			}
		}
		return nil
	})
}
