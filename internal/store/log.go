package store

import (
	"context"
	"database/sql"
	"regexp"
	"strconv"
	"time"
)

// Action is a kind of entry in the log of moderation.
type Action string

const (
	ActPostDelete     Action = "post_delete"
	ActThreadDelete   Action = "thread_delete"
	ActThreadLock     Action = "thread_lock"
	ActThreadUnlock   Action = "thread_unlock"
	ActReportClose    Action = "report_close"
	ActBan            Action = "ban"
	ActUnban          Action = "unban"
	ActRoleUser       Action = "role_user"
	ActRoleMod        Action = "role_mod"
	ActRoleAdmin      Action = "role_admin"
	ActPasswordLink   Action = "password_link"
	ActInviteNew      Action = "invite_new"
	ActInviteRevoke   Action = "invite_revoke"
	ActCategoryNew    Action = "category_new"
	ActCategoryMove   Action = "category_move"
	ActCategoryEdit   Action = "category_edit"
	ActCategoryDelete Action = "category_delete"
	ActBoardNew       Action = "board_new"
	ActBoardMove      Action = "board_move"
	ActBoardEdit      Action = "board_edit"
	ActBoardDelete    Action = "board_delete"
	ActReactionNew    Action = "reaction_new"
	ActReactionMove   Action = "reaction_move"
	ActReactionEdit   Action = "reaction_edit"
	ActReactionImport Action = "reaction_import"
	ActInstanceEdit   Action = "instance_edit"
	ActBrandLogo      Action = "brand_logo"
	ActBrandMascot    Action = "brand_mascot"
	ActBrandIcon      Action = "brand_icon"
	ActBrandCSS       Action = "brand_css"
	ActLogoText       Action = "logo_text"
	ActLogoTextOff    Action = "logo_text_off"
	ActMascotOn       Action = "mascot_on"
	ActMascotOff      Action = "mascot_off"
	ActCSSOn          Action = "css_on"
	ActCSSOff         Action = "css_off"
)

// Actions lists all of them; each has a text in the interface.
var Actions = []Action{ActPostDelete, ActThreadDelete, ActThreadLock, ActThreadUnlock, ActReportClose, ActBan, ActUnban,
	ActRoleUser, ActRoleMod, ActRoleAdmin, ActPasswordLink, ActInviteNew, ActInviteRevoke, ActCategoryNew, ActCategoryMove, ActCategoryEdit,
	ActCategoryDelete, ActBoardNew, ActBoardMove, ActBoardEdit, ActBoardDelete, ActReactionNew, ActReactionMove, ActReactionEdit, ActReactionImport, ActInstanceEdit, ActBrandLogo,
	ActBrandMascot, ActBrandIcon, ActBrandCSS, ActLogoText, ActLogoTextOff, ActMascotOn, ActMascotOff, ActCSSOn, ActCSSOff}

type actorKey struct{}

// By says who is behind the changes made with this context. They are written to
// the log together with the change, or neither is. Changes without anybody, such
// as those by commands on the server, are not logged.
func By(ctx context.Context, u *User) context.Context { return context.WithValue(ctx, actorKey{}, u) }

func actor(ctx context.Context) *User {
	u, _ := ctx.Value(actorKey{}).(*User)
	return u
}

// secret matches the tokens of links. People can paste one anywhere.
var secret = regexp.MustCompile(`[A-Za-z0-9_-]{32,}`)

// record adds an entry to the log.
func (s *Store) record(ctx context.Context, tx *sql.Tx, a Action, about, note string, until time.Time) error {
	by := actor(ctx)
	if by == nil {
		return nil
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO mod_log (created_at, user_id, action, about, note, until) VALUES (?, ?, ?, ?, ?, ?)",
		s.now(), by.ID, a, secret.ReplaceAllString(about, "…"), secret.ReplaceAllString(note, "…"), nullTime(until))
	return err
}

// recordUser is record about a person.
func (s *Store) recordUser(ctx context.Context, tx *sql.Tx, a Action, id int64, note string, until time.Time) error {
	var name string
	if err := tx.QueryRowContext(ctx, "SELECT name FROM users WHERE id = ?", id).Scan(&name); err != nil {
		return notFound(err)
	}
	return s.record(ctx, tx, a, name, note, until)
}

func number(id int64) string { return strconv.FormatInt(id, 10) }

// renamed is the note of a change, empty when the name stayed.
func renamed(was, is string) string {
	if was == is {
		return ""
	}
	return was + " → " + is
}

type LogEntry struct {
	At     time.Time
	By     string
	Action Action
	About  string // a name, a number or an address
	Note   string
	Until  time.Time // zero = no end
}

// Log returns the newest entries first.
func (s *Store) Log(ctx context.Context, limit, offset int) ([]LogEntry, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT l.created_at, coalesce(u.name, ''), l.action, l.about, l.note, l.until
		FROM mod_log l LEFT JOIN users u ON u.id = l.user_id ORDER BY l.id DESC LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LogEntry
	for rows.Next() {
		var e LogEntry
		var at int64
		var until sql.NullInt64
		if err := rows.Scan(&at, &e.By, &e.Action, &e.About, &e.Note, &until); err != nil {
			return nil, err
		}
		e.At, e.Until = time.Unix(at, 0), fromNull(until)
		out = append(out, e)
	}
	return out, rows.Err()
}
