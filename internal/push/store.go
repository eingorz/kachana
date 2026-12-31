package push

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"strings"
	"time"
)

// Prefs say what a user wants to hear about.
type Prefs struct {
	Replies, Mentions, Threads bool
}

var defaultPrefs = Prefs{Replies: true, Mentions: true}

// Device is a subscription together with the language of its owner; Lang is
// "" when the instance default applies.
type Device struct {
	Subscription
	Lang string
}

// Store is all the state the package needs. A session is an opaque string
// that identifies one login.
type Store interface {
	// VAPIDKey returns the stored key; when there is none, it stores fresh
	// and returns that.
	VAPIDKey(ctx context.Context, fresh []byte) ([]byte, error)

	// Subscribe ties sub to a session, replacing what the session or the
	// endpoint had before. It must disappear together with the session.
	Subscribe(ctx context.Context, session string, sub Subscription) error
	Unsubscribe(ctx context.Context, endpoint string) error
	// Devices lists subscriptions of a user in valid sessions.
	Devices(ctx context.Context, user int64) ([]Device, error)
	// Active reports whether endpoint still belongs to user.
	Active(ctx context.Context, user int64, endpoint string) (bool, error)

	Prefs(ctx context.Context, user int64) (Prefs, error)
	SetPrefs(ctx context.Context, user int64, p Prefs) error

	// PostAuthors lists who wrote the given posts.
	PostAuthors(ctx context.Context, posts []int64) ([]int64, error)
	// UsersNamed resolves lower-case names, ignoring unknown ones.
	UsersNamed(ctx context.Context, names []string) ([]int64, error)
	// ThreadFollowers lists users with Prefs.Threads on.
	ThreadFollowers(ctx context.Context) ([]int64, error)
}

// Schema creates the tables of SQLStore; it belongs into a migration.
//
//go:embed schema.sql
var Schema string

// maxDevices limits how many requests one post can cause per user.
const maxDevices = 20

// SQLStore keeps the state in the database of the instance. Besides its own
// tables it reads users, sessions and posts. Foreign keys must be enabled.
type SQLStore struct {
	DB  *sql.DB
	Now func() time.Time // nil = time.Now
}

var _ Store = (*SQLStore)(nil)

func (s *SQLStore) now() int64 {
	if s.Now != nil {
		return s.Now().Unix()
	}
	return time.Now().Unix()
}

func (s *SQLStore) VAPIDKey(ctx context.Context, fresh []byte) (key []byte, err error) {
	if _, err = s.DB.ExecContext(ctx, "INSERT INTO push_vapid (id, private_key) VALUES (1, ?) ON CONFLICT DO NOTHING", fresh); err != nil {
		return nil, err
	}
	err = s.DB.QueryRowContext(ctx, "SELECT private_key FROM push_vapid WHERE id = 1").Scan(&key)
	return key, err
}

func (s *SQLStore) Subscribe(ctx context.Context, session string, sub Subscription) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM push_subscriptions WHERE session = ? OR endpoint = ?", session, sub.Endpoint); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO push_subscriptions (endpoint, session, p256dh, auth, created_at) VALUES (?, ?, ?, ?, ?)",
		sub.Endpoint, session, sub.P256dh, sub.Auth, s.now()); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *SQLStore) Unsubscribe(ctx context.Context, endpoint string) error {
	_, err := s.DB.ExecContext(ctx, "DELETE FROM push_subscriptions WHERE endpoint = ?", endpoint)
	return err
}

// Arguments: user, now, now.
const activeFrom = ` FROM push_subscriptions p JOIN sessions s ON s.token_hash = p.session JOIN users u ON u.id = s.user_id
	WHERE u.id = ? AND s.expires_at > ? AND (u.banned = 0 OR u.banned_until <= ?)`

func (s *SQLStore) Devices(ctx context.Context, user int64) ([]Device, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT p.endpoint, p.p256dh, p.auth, u.lang"+activeFrom+
		" ORDER BY p.created_at DESC LIMIT ?", user, s.now(), s.now(), maxDevices)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Device
	for rows.Next() {
		var d Device
		if err := rows.Scan(&d.Endpoint, &d.P256dh, &d.Auth, &d.Lang); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *SQLStore) Active(ctx context.Context, user int64, endpoint string) (ok bool, err error) {
	err = s.DB.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1"+activeFrom+" AND p.endpoint = ?)",
		user, s.now(), s.now(), endpoint).Scan(&ok)
	return ok, err
}

func (s *SQLStore) Prefs(ctx context.Context, user int64) (Prefs, error) {
	var p Prefs
	err := s.DB.QueryRowContext(ctx, "SELECT replies, mentions, threads FROM push_prefs WHERE user_id = ?", user).
		Scan(&p.Replies, &p.Mentions, &p.Threads)
	if errors.Is(err, sql.ErrNoRows) {
		return defaultPrefs, nil
	}
	return p, err
}

func (s *SQLStore) SetPrefs(ctx context.Context, user int64, p Prefs) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO push_prefs (user_id, replies, mentions, threads) VALUES (?, ?, ?, ?)
		ON CONFLICT (user_id) DO UPDATE SET replies = excluded.replies, mentions = excluded.mentions, threads = excluded.threads`,
		user, p.Replies, p.Mentions, p.Threads)
	return err
}

func (s *SQLStore) PostAuthors(ctx context.Context, posts []int64) ([]int64, error) {
	return ids(ctx, s.DB, "SELECT DISTINCT user_id FROM posts WHERE deleted = 0 AND user_id IS NOT NULL AND id IN ", posts)
}

func (s *SQLStore) UsersNamed(ctx context.Context, names []string) ([]int64, error) {
	return ids(ctx, s.DB, "SELECT id FROM users WHERE name_key IN ", names)
}

func (s *SQLStore) ThreadFollowers(ctx context.Context) ([]int64, error) {
	return ids(ctx, s.DB, "SELECT user_id FROM push_prefs WHERE threads IN ", []int64{1})
}

// ids runs a query that ends with an IN list and returns a column of numbers.
func ids[T any](ctx context.Context, db *sql.DB, query string, in []T) ([]int64, error) {
	if len(in) == 0 {
		return nil, nil
	}
	args := make([]any, len(in))
	for i, v := range in {
		args[i] = v
	}
	rows, err := db.QueryContext(ctx, query+"("+strings.TrimSuffix(strings.Repeat("?,", len(in)), ",")+")", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
