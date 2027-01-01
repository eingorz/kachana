package web

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/eingorz/kachana/internal/store"
)

const maxThreadLimit = 10000

func (q *request) number(name string, lo, hi int) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(q.PostFormValue(name)))
	if err != nil || n < lo || n > hi {
		return 0, invalid("error.number", lo, hi)
	}
	return n, nil
}

// line reads a required one-line text.
func (q *request) line(name string, max int) (string, error) {
	return oneLine(q.PostFormValue(name), max)
}

func oneLine(v string, max int) (string, error) {
	v = strings.Join(strings.Fields(v), " ")
	if v == "" {
		return "", invalid("error.required")
	}
	if utf8.RuneCountInString(v) > max {
		return "", invalid("error.too_long", max)
	}
	return v, nil
}

// Invites

type inviteView struct {
	store.Invite
	Link siteLink
}

func (s *Server) invites(q *request) error { return q.showInvites(nil) }

func (q *request) showInvites(formErr error) error {
	list, err := q.s.store.Invites(q.Context())
	if err != nil {
		return err
	}
	views := make([]inviteView, len(list))
	for i, inv := range list {
		views[i] = inviteView{inv, q.s.link("/invite/" + inv.Token)}
	}
	status := http.StatusOK
	if formErr != nil {
		status = http.StatusUnprocessableEntity
	}
	return q.renderErr(status, "invites", q.T("invites.title"), views, formErr)
}

func (s *Server) newInvite(q *request) error {
	uses, err := q.number("uses", 0, 1000)
	if err != nil {
		return q.showInvites(err)
	}
	days, err := q.number("days", 0, 365)
	if err != nil {
		return q.showInvites(err)
	}
	var expires time.Time
	if days > 0 {
		expires = s.store.Now().AddDate(0, 0, days)
	}
	if _, err := s.store.NewInvite(q.Context(), q.user.ID, expires, uses); err != nil {
		return err
	}
	return q.redirect("/mod/invites?ok=invite")
}

func (s *Server) revokeInvite(q *request) error {
	id, err := q.id("id")
	if err != nil {
		return err
	}
	if err := s.store.RevokeInvite(q.Context(), id); err != nil {
		return err
	}
	return q.redirect("/mod/invites?ok=revoked")
}

// People

type userView struct {
	ID          int64
	Name        string
	AvatarKey   string
	Role        store.Role
	Banned      bool
	BannedUntil time.Time
	BanReason   string
	CanBan      bool
}

// canBan: moderators may ban ordinary users, admins everyone but admins.
func canBan(by, target *store.User) bool {
	if by.ID == target.ID || target.Role == store.RoleAdmin {
		return false
	}
	return by.IsAdmin() || by.IsMod() && target.Role == store.RoleUser
}

func (q *request) viewUser(u *store.User) userView {
	v := userView{ID: u.ID, Name: u.Name, AvatarKey: u.AvatarKey, Role: u.Role, CanBan: canBan(q.user, u)}
	if q.user.IsMod() {
		v.Banned, v.BannedUntil, v.BanReason = u.Banned, u.BannedUntil, u.BanReason
	}
	return v
}

type usersData struct {
	Users []userView
	// Set right after an admin made a one-time password link.
	LinkFor string
	Link    siteLink
}

func (s *Server) users(q *request) error { return q.showUsers(http.StatusOK, usersData{}, nil) }

func (q *request) showUsers(status int, d usersData, formErr error) error {
	list, err := q.s.store.Users(q.Context())
	if err != nil {
		return err
	}
	for _, u := range list {
		d.Users = append(d.Users, q.viewUser(u))
	}
	return q.renderErr(status, "users", q.T("users.title"), d, formErr)
}

func (q *request) target() (*store.User, error) {
	id, err := q.id("id")
	if err != nil {
		return nil, err
	}
	return q.s.store.UserByID(q.Context(), id)
}

func (s *Server) ban(q *request) error {
	u, err := q.target()
	if err != nil {
		return err
	}
	if !canBan(q.user, u) {
		return errForbidden
	}
	days, err := q.number("days", 0, 3650)
	if err != nil {
		return err
	}
	reason := strings.Join(strings.Fields(q.PostFormValue("reason")), " ")
	if utf8.RuneCountInString(reason) > 200 {
		return invalid("error.too_long", 200)
	}
	var until time.Time
	if days > 0 {
		until = s.store.Now().AddDate(0, 0, days)
	}
	shared, err := s.store.Ban(q.Context(), u.ID, until, reason)
	if err != nil {
		return err
	}
	if shared {
		return q.redirect("/mod/users?ok=banned_invite")
	}
	return q.redirect("/mod/users?ok=banned")
}

func (s *Server) unban(q *request) error {
	u, err := q.target()
	if err != nil {
		return err
	}
	if !canBan(q.user, u) {
		return errForbidden
	}
	if err := s.store.Unban(q.Context(), u.ID); err != nil {
		return err
	}
	return q.redirect("/mod/users?ok=unbanned")
}

func (s *Server) setRole(q *request) error {
	u, err := q.target()
	if err != nil {
		return err
	}
	role := store.Role(q.PostFormValue("role"))
	if !oneOf(string(role), string(store.RoleUser), string(store.RoleMod), string(store.RoleAdmin)) {
		return errBadInput
	}
	err = s.store.SetRole(q.Context(), u.ID, role)
	if errors.Is(err, store.ErrLastAdmin) {
		return q.showUsers(http.StatusUnprocessableEntity, usersData{}, invalid("error.last_admin"))
	}
	if err != nil {
		return err
	}
	return q.redirect("/mod/users?ok=saved")
}

func (s *Server) newPasswordLink(q *request) error {
	u, err := q.target()
	if err != nil {
		return err
	}
	token, err := s.store.NewPasswordLink(q.Context(), u.ID, q.user.ID)
	if err != nil {
		return err
	}
	return q.showUsers(http.StatusOK, usersData{LinkFor: u.Name, Link: s.link("/password/" + token)}, nil)
}
