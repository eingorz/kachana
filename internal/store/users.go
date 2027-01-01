package store

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
	"time"

	"github.com/eingorz/kachana/internal/auth"
	"github.com/eingorz/kachana/internal/media"
)

type Role string

const (
	RoleUser  Role = "user"
	RoleMod   Role = "mod"
	RoleAdmin Role = "admin"
)

type User struct {
	ID           int64
	Name         string
	PasswordHash string
	Role         Role
	Bio          string
	AvatarKey    string
	Accent       string // empty = instance default
	Theme        string // empty = instance default
	Lang         string // empty = instance default
	PostAnon     bool
	CreatedAt    time.Time
	Banned       bool
	BannedUntil  time.Time // zero = no end
	BanReason    string
}

// IsMod is true for moderators and admins.
func (u *User) IsMod() bool   { return u != nil && (u.Role == RoleMod || u.Role == RoleAdmin) }
func (u *User) IsAdmin() bool { return u != nil && u.Role == RoleAdmin }

const userCols = `u.id, u.name, u.password_hash, u.role, u.bio, CASE WHEN f.missing = 0 THEN f.key ELSE '' END, u.accent, u.theme, u.lang,
	u.post_anon, u.created_at, u.banned, u.banned_until, u.ban_reason`
const userFrom = ` FROM users u LEFT JOIN files f ON f.id = u.avatar_file_id `

func (s *Store) scanUser(row interface{ Scan(...any) error }, extra ...any) (*User, error) {
	var u User
	var created int64
	var until sql.NullInt64
	dest := append([]any{&u.ID, &u.Name, &u.PasswordHash, &u.Role, &u.Bio, &u.AvatarKey, &u.Accent, &u.Theme, &u.Lang,
		&u.PostAnon, &created, &u.Banned, &until, &u.BanReason}, extra...)
	if err := row.Scan(dest...); err != nil {
		return nil, notFound(err)
	}
	u.CreatedAt, u.BannedUntil = time.Unix(created, 0), fromNull(until)
	if u.Banned && until.Valid && until.Int64 <= s.now() {
		u.Banned, u.BannedUntil, u.BanReason = false, time.Time{}, ""
	}
	return &u, nil
}

func nameKey(name string) string { return strings.ToLower(name) }

func (s *Store) UserByName(ctx context.Context, name string) (*User, error) {
	return s.scanUser(s.db.QueryRowContext(ctx, "SELECT "+userCols+userFrom+"WHERE u.name_key = ?", nameKey(name)))
}

// UsersNamed maps lower-case names to the names of existing accounts.
func (s *Store) UsersNamed(ctx context.Context, names []string) (map[string]string, error) {
	out := map[string]string{}
	for len(names) > 0 {
		n := min(len(names), 500)
		list, args := inList(names[:n])
		names = names[n:]
		rows, err := s.db.QueryContext(ctx, "SELECT name_key, name FROM users WHERE name_key IN "+list, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var key, name string
			if err := rows.Scan(&key, &name); err != nil {
				return nil, err
			}
			out[key] = name
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Store) UserByID(ctx context.Context, id int64) (*User, error) {
	return s.scanUser(s.db.QueryRowContext(ctx, "SELECT "+userCols+userFrom+"WHERE u.id = ?", id))
}

func (s *Store) Users(ctx context.Context) ([]*User, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+userCols+userFrom+"ORDER BY u.name_key")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*User
	for rows.Next() {
		u, err := s.scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) HasUsers(ctx context.Context) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM users)").Scan(&n)
	return n > 0, err
}

func insertUser(ctx context.Context, tx *sql.Tx, now int64, name, hash string, role Role, invite any) (int64, error) {
	res, err := tx.ExecContext(ctx, `INSERT INTO users (name, name_key, password_hash, role, created_at, invite_id)
		VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (name_key) DO NOTHING`, name, nameKey(name), hash, role, now, invite)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, ErrNameTaken
	}
	return res.LastInsertId()
}

// Setup creates the first admin and the initial settings, including the step
// the setup continues with. It works only once.
func (s *Store) Setup(ctx context.Context, name, hash string, st Settings) (int64, error) {
	var id int64
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM users").Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrSetupDone
		}
		if _, err := saveSettings(ctx, tx, st); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE settings SET value = ? WHERE key = 'setup'", st.Setup); err != nil {
			return err
		}
		var err error
		id, err = insertUser(ctx, tx, s.now(), name, hash, RoleAdmin, nil)
		return err
	})
	return id, err
}

// Register uses up one invite and creates the account, or does neither.
func (s *Store) Register(ctx context.Context, token, name, hash string) (int64, error) {
	var id int64
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var invite int64
		err := tx.QueryRowContext(ctx, `UPDATE invites SET uses = uses + 1
			WHERE token = ? AND `+inviteValid+` RETURNING id`, token, s.now()).Scan(&invite)
		if err == sql.ErrNoRows {
			return ErrInvite
		}
		if err != nil {
			return err
		}
		id, err = insertUser(ctx, tx, s.now(), name, hash, RoleUser, invite)
		return err
	})
	return id, err
}

type Profile struct {
	Bio, Accent, Theme, Lang string
	PostAnon                 bool
}

func (s *Store) SaveProfile(ctx context.Context, id int64, p Profile) error {
	_, err := s.db.ExecContext(ctx, "UPDATE users SET bio = ?, accent = ?, theme = ?, lang = ?, post_anon = ? WHERE id = ?",
		p.Bio, p.Accent, p.Theme, p.Lang, p.PostAnon, id)
	return err
}

// SetAvatar replaces the avatar; nil removes it.
func (s *Store) SetAvatar(ctx context.Context, id int64, im *media.Image) error {
	var key string
	if im != nil {
		var err error
		if key, err = s.writeFile(upload{image: im}); err != nil {
			return err
		}
	}
	var old []string
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		if old, err = deleteFileRows(ctx, tx, "id = (SELECT avatar_file_id FROM users WHERE id = ?)", id); err != nil || im == nil {
			return err
		}
		file, err := insertFile(ctx, tx, key, upload{image: im})
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE users SET avatar_file_id = ? WHERE id = ?", file, id)
		return err
	})
	if err != nil {
		if key != "" {
			s.removeFiles(key)
		}
		return err
	}
	s.removeFiles(old...)
	return nil
}

// SetPassword changes the password and ends every session of the user.
func (s *Store) SetPassword(ctx context.Context, id int64, hash string) error {
	return s.tx(ctx, func(tx *sql.Tx) error { return setPassword(ctx, tx, id, hash) })
}

func setPassword(ctx context.Context, tx *sql.Tx, id int64, hash string) error {
	for _, q := range []string{"DELETE FROM sessions WHERE user_id = ?", "DELETE FROM password_links WHERE user_id = ?"} {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, "UPDATE users SET password_hash = ? WHERE id = ?", hash, id)
	return err
}

var roleRank = map[Role]int{RoleUser: 0, RoleMod: 1, RoleAdmin: 2}

// SetRole changes the role. A lower one also takes back the invites and
// password links the person has given out.
func (s *Store) SetRole(ctx context.Context, id int64, role Role) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var was Role
		if err := tx.QueryRowContext(ctx, "SELECT role FROM users WHERE id = ?", id).Scan(&was); err != nil {
			return notFound(err)
		}
		if roleRank[role] < roleRank[was] {
			if _, err := tx.ExecContext(ctx, "UPDATE invites SET revoked = 1 WHERE created_by = ?", id); err != nil {
				return err
			}
			// Nobody knows who made a link without an author.
			if _, err := tx.ExecContext(ctx, "DELETE FROM password_links WHERE created_by = ?1 OR created_by IS NULL AND ?2 = 'admin'", id, was); err != nil {
				return err
			}
		}
		if err := must(tx.ExecContext(ctx, "UPDATE users SET role = ? WHERE id = ?", role, id)); err != nil {
			return err
		}
		var admins int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM users WHERE role = 'admin'").Scan(&admins); err != nil {
			return err
		}
		if admins == 0 {
			return ErrLastAdmin
		}
		if role == was {
			return nil
		}
		return s.recordUser(ctx, tx, map[Role]Action{RoleUser: ActRoleUser, RoleMod: ActRoleMod, RoleAdmin: ActRoleAdmin}[role], id, "", time.Time{})
	})
}

// Ban blocks the account, ends its sessions and revokes the invites it made,
// and also the one it came with, or the person would be back in a minute. It
// reports whether that one still worked, because others may be waiting for it.
func (s *Store) Ban(ctx context.Context, id int64, until time.Time, reason string) (shared bool, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if err := must(tx.ExecContext(ctx, "UPDATE users SET banned = 1, banned_until = ?, ban_reason = ? WHERE id = ?",
			nullTime(until), reason, id)); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM invites WHERE id = (SELECT invite_id FROM users WHERE id = ?) AND "+inviteValid+")",
			id, s.now()).Scan(&shared); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE invites SET revoked = 1 WHERE created_by = ?1 OR id = (SELECT invite_id FROM users WHERE id = ?1)", id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = ?", id); err != nil {
			return err
		}
		return s.recordUser(ctx, tx, ActBan, id, reason, until)
	})
	return shared, err
}

func (s *Store) Unban(ctx context.Context, id int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var banned bool
		if err := tx.QueryRowContext(ctx, "SELECT banned FROM users WHERE id = ?", id).Scan(&banned); err != nil || !banned {
			return notFound(err)
		}
		if _, err := tx.ExecContext(ctx, "UPDATE users SET banned = 0, banned_until = NULL, ban_reason = '' WHERE id = ?", id); err != nil {
			return err
		}
		return s.recordUser(ctx, tx, ActUnban, id, "", time.Time{})
	})
}

// Sessions

const SessionLength = 60 * 24 * time.Hour

type Session struct {
	User *User
	CSRF string
}

// NewSession returns the token for the cookie; only its hash is stored.
func (s *Store) NewSession(ctx context.Context, userID int64) (string, error) {
	token, now := auth.Token(), s.Now()
	return token, s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE expires_at <= ?", now.Unix()); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO sessions (token_hash, user_id, csrf, created_at, expires_at) VALUES (?, ?, ?, ?, ?)",
			auth.HashToken(token), userID, auth.Token(), now.Unix(), now.Add(SessionLength).Unix())
		return err
	})
}

// Session resolves a cookie. A banned user has no session.
func (s *Store) Session(ctx context.Context, token string) (*Session, error) {
	var ses Session
	u, err := s.scanUser(s.db.QueryRowContext(ctx, "SELECT "+userCols+", se.csrf"+userFrom+
		"JOIN sessions se ON se.user_id = u.id WHERE se.token_hash = ? AND se.expires_at > ?",
		auth.HashToken(token), s.now()), &ses.CSRF)
	if err != nil {
		return nil, err
	}
	if u.Banned {
		return nil, ErrNotFound
	}
	ses.User = u
	return &ses, nil
}

func (s *Store) DeleteSession(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE token_hash = ?", auth.HashToken(token))
	return err
}

// Invites

type Invite struct {
	ID        int64
	Token     string
	CreatedBy string
	CreatedAt time.Time
	ExpiresAt time.Time // zero = never
	MaxUses   int       // 0 = unlimited
	Uses      int
}

// inviteValid takes one argument: the current time.
const inviteValid = "revoked = 0 AND (max_uses = 0 OR uses < max_uses) AND (expires_at IS NULL OR expires_at > ?)"

func (s *Store) NewInvite(ctx context.Context, by int64, expires time.Time, maxUses int) (string, error) {
	token := auth.Token()
	return token, s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "INSERT INTO invites (token, created_by, created_at, expires_at, max_uses) VALUES (?, ?, ?, ?, ?)",
			token, by, s.now(), nullTime(expires), maxUses)
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		return s.record(ctx, tx, ActInviteNew, number(id), strconv.Itoa(maxUses), expires)
	})
}

func (s *Store) InviteValid(ctx context.Context, token string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM invites WHERE token = ? AND "+inviteValid, token, s.now()).Scan(&n)
	return n > 0, err
}

// Invites lists the ones that still work.
func (s *Store) Invites(ctx context.Context) ([]Invite, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT i.id, i.token, coalesce(u.name, ''), i.created_at, i.expires_at, i.max_uses, i.uses
		FROM invites i LEFT JOIN users u ON u.id = i.created_by WHERE `+inviteValid+` ORDER BY i.id DESC`, s.now())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Invite
	for rows.Next() {
		var i Invite
		var created int64
		var expires sql.NullInt64
		if err := rows.Scan(&i.ID, &i.Token, &i.CreatedBy, &created, &expires, &i.MaxUses, &i.Uses); err != nil {
			return nil, err
		}
		i.CreatedAt, i.ExpiresAt = time.Unix(created, 0), fromNull(expires)
		out = append(out, i)
	}
	return out, rows.Err()
}

func (s *Store) RevokeInvite(ctx context.Context, id int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var revoked bool
		if err := tx.QueryRowContext(ctx, "SELECT revoked FROM invites WHERE id = ?", id).Scan(&revoked); err != nil || revoked {
			return notFound(err)
		}
		if _, err := tx.ExecContext(ctx, "UPDATE invites SET revoked = 1 WHERE id = ?", id); err != nil {
			return err
		}
		return s.record(ctx, tx, ActInviteRevoke, number(id), "", time.Time{})
	})
}

// One-time password links

const PasswordLinkLength = 48 * time.Hour

// NewPasswordLink lets userID set a new password; by is the admin who asked.
func (s *Store) NewPasswordLink(ctx context.Context, userID, by int64) (string, error) {
	token := auth.Token()
	return token, s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO password_links (token_hash, user_id, expires_at, created_by) VALUES (?, ?, ?, ?)",
			auth.HashToken(token), userID, s.Now().Add(PasswordLinkLength).Unix(), by); err != nil {
			return err
		}
		return s.recordUser(ctx, tx, ActPasswordLink, userID, "", time.Time{})
	})
}

// PasswordLinkUser returns whose password a link sets.
func (s *Store) PasswordLinkUser(ctx context.Context, token string) (*User, error) {
	return s.scanUser(s.db.QueryRowContext(ctx, "SELECT "+userCols+userFrom+
		"JOIN password_links p ON p.user_id = u.id WHERE p.token_hash = ? AND p.expires_at > ?", auth.HashToken(token), s.now()))
}

func (s *Store) UsePasswordLink(ctx context.Context, token, hash string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var id int64
		err := tx.QueryRowContext(ctx, "DELETE FROM password_links WHERE token_hash = ? AND expires_at > ? RETURNING user_id",
			auth.HashToken(token), s.now()).Scan(&id)
		if err != nil {
			return notFound(err)
		}
		return setPassword(ctx, tx, id, hash)
	})
}
