package web

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/eingorz/kachana/internal/auth"
	"github.com/eingorz/kachana/internal/i18n"
	"github.com/eingorz/kachana/internal/media"
	"github.com/eingorz/kachana/internal/store"
)

const (
	minPassword = 8
	maxPassword = 200
	maxBio      = 500

	loginsPerUserIP = 10
	loginsPerUser   = 100
	loginsPerIP     = 60
)

var validName = regexp.MustCompile(`^[\p{Latin}0-9][\p{Latin}0-9_.-]{1,23}$`)

func (q *request) checkName(name string) error {
	if !validName.MatchString(name) {
		return invalid("error.name")
	}
	if strings.EqualFold(name, q.settings.AnonName) {
		return invalid("error.name_taken")
	}
	return nil
}

func checkPassword(pw, again string) error {
	if utf8.RuneCountInString(pw) < minPassword || len(pw) > maxPassword {
		return invalid("error.password_short", minPassword)
	}
	if pw != again {
		return invalid("error.password_mismatch")
	}
	return nil
}

func (q *request) setCookie(value string, maxAge int) {
	http.SetCookie(q.w, &http.Cookie{Name: q.s.cookie, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: q.s.cfg.Secure(), SameSite: http.SameSiteLaxMode})
}

func (q *request) startSession(userID int64) error {
	token, err := q.s.store.NewSession(q.Context(), userID)
	if err != nil {
		return err
	}
	q.setCookie(token, int(store.SessionLength/time.Second))
	return nil
}

type accountForm struct {
	Code string
	Name string
	Next string
}

// Login

func safeNext(next string) string {
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.ContainsAny(next, "\\\r\n\t") {
		return "/"
	}
	return next
}

func (s *Server) loginPage(q *request) error {
	next := safeNext(q.URL.Query().Get("next"))
	if q.user != nil {
		return q.redirect(next)
	}
	return q.render(http.StatusOK, "login", q.T("login.title"), accountForm{Next: next})
}

func (s *Server) login(q *request) error {
	name, next := q.text("name"), safeNext(q.PostFormValue("next"))
	again := func(status int, err error) error {
		return q.renderErr(status, "login", q.T("login.title"), accountForm{Name: name, Next: next}, err)
	}
	ip, key := s.clientIP(q.Request), strings.ToLower(name)
	if len(key) > 100 {
		key = key[:100]
	}
	// The address comes first: once it is used up, made-up names must not fill
	// the memory with more counters.
	if !s.logins.Take("ip\x00"+ip, loginsPerIP) || !s.logins.Take("pair\x00"+ip+"\x00"+key, loginsPerUserIP) ||
		!s.logins.Take("user\x00"+key, loginsPerUser) {
		return again(http.StatusTooManyRequests, invalid("error.login_limit"))
	}
	password := q.PostFormValue("password")
	u, err := s.store.UserByName(q.Context(), name)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	hash := ""
	if u != nil {
		hash = u.PasswordHash
	}
	if len(password) > maxPassword || !auth.CheckPassword(hash, password) {
		return again(http.StatusUnauthorized, invalid("error.login"))
	}
	s.logins.Release("pair\x00" + ip + "\x00" + key)
	s.logins.Release("user\x00" + key)
	s.logins.Release("ip\x00" + ip)
	if u.Banned {
		reason := u.BanReason
		if reason == "" {
			reason = "–"
		}
		if u.BannedUntil.IsZero() {
			return again(http.StatusForbidden, invalid("error.banned", reason))
		}
		return again(http.StatusForbidden, invalid("error.banned_until", page{request: q}.Date(u.BannedUntil), reason))
	}
	if err := q.startSession(u.ID); err != nil {
		return err
	}
	return q.redirect(next)
}

func (s *Server) logout(q *request) error {
	if c, err := q.Cookie(s.cookie); err == nil {
		if err := s.store.DeleteSession(q.Context(), c.Value); err != nil {
			return err
		}
	}
	q.setCookie("", -1)
	return q.redirect("/login")
}

// Registration

// inviteCode finds the code in what somebody opened or pasted: a whole link,
// whatever its address, or the code alone. Chats add dots, brackets and spaces.
func inviteCode(s string) string {
	if i := strings.LastIndex(s, "/invite/"); i >= 0 {
		s = s[i+len("/invite/"):]
	}
	return inviteToken.FindString(s)
}

var inviteToken = regexp.MustCompile(`[A-Za-z0-9_-]{32}`) // as made by auth.Token

// showInvite is the page for everybody whose invite did not open the
// registration.
func (q *request) showInvite(written string, err error) error {
	status := http.StatusOK
	var fe formError
	if errors.As(err, &fe) {
		switch status = http.StatusUnprocessableEntity; fe.key {
		case "error.invite":
			status = http.StatusNotFound
		case "error.login_limit":
			status = http.StatusTooManyRequests
		}
	}
	return q.renderErr(status, "invite", q.T("invite.title"), written, err)
}

func (s *Server) invitePage(q *request) error { return q.showInvite("", nil) }

// openInvite leads to the registration at the address the visitor came to.
func (s *Server) openInvite(q *request) error {
	written := strings.TrimSpace(q.PostFormValue("link"))
	code := inviteCode(written)
	if code == "" {
		return q.showInvite(written[:min(len(written), 2000)], invalid("invite.unknown"))
	}
	return q.redirect("/invite/" + code)
}

// invited returns the code from the address when it works. Otherwise it
// answers the request.
func (q *request) invited() (code string, err error) {
	if q.user != nil {
		return "", q.showInvite("", nil)
	}
	key := "invite\x00" + q.s.clientIP(q.Request)
	if !q.s.logins.Take(key, loginsPerIP) {
		return "", q.showInvite("", invalid("error.login_limit"))
	}
	code = inviteCode(q.PathValue("token"))
	if ok, err := q.s.store.InviteValid(q.Context(), code); err != nil {
		return "", err
	} else if !ok {
		return "", q.showInvite("", invalid("error.invite"))
	}
	q.s.logins.Release(key)
	return code, nil
}

func (s *Server) registerPage(q *request) error {
	if code, err := q.invited(); code == "" {
		return err
	}
	return q.render(http.StatusOK, "register", q.T("register.title"), accountForm{})
}

func (s *Server) register(q *request) error {
	token, err := q.invited()
	if token == "" {
		return err
	}
	name := q.text("name")
	again := func(err error) error {
		return q.renderErr(http.StatusUnprocessableEntity, "register", q.T("register.title"), accountForm{Name: name}, err)
	}
	if err := q.checkName(name); err != nil {
		return again(err)
	}
	if err := checkPassword(q.PostFormValue("password"), q.PostFormValue("password2")); err != nil {
		return again(err)
	}
	id, err := s.store.Register(q.Context(), token, name, auth.HashPassword(q.PostFormValue("password")))
	switch {
	case errors.Is(err, store.ErrInvite):
		return q.showInvite("", invalid("error.invite"))
	case errors.Is(err, store.ErrNameTaken):
		return again(invalid("error.name_taken"))
	case err != nil:
		return err
	}
	if err := q.startSession(id); err != nil {
		return err
	}
	return q.redirect("/")
}

// One-time password link from an admin

func (s *Server) passwordLinkPage(q *request) error {
	u, err := s.store.PasswordLinkUser(q.Context(), q.PathValue("token"))
	if errors.Is(err, store.ErrNotFound) {
		return httpError{http.StatusNotFound, "error.password_link"}
	}
	if err != nil {
		return err
	}
	return q.render(http.StatusOK, "password", q.T("password.title"), u.Name)
}

func (s *Server) passwordLink(q *request) error {
	token := q.PathValue("token")
	u, err := s.store.PasswordLinkUser(q.Context(), token)
	if errors.Is(err, store.ErrNotFound) {
		return httpError{http.StatusNotFound, "error.password_link"}
	}
	if err != nil {
		return err
	}
	if err := checkPassword(q.PostFormValue("password"), q.PostFormValue("password2")); err != nil {
		return q.renderErr(http.StatusUnprocessableEntity, "password", q.T("password.title"), u.Name, err)
	}
	if err := s.store.UsePasswordLink(q.Context(), token, auth.HashPassword(q.PostFormValue("password"))); err != nil {
		return err
	}
	return q.redirect("/login?ok=password")
}

// Settings

func (s *Server) settingsPage(q *request) error {
	return q.render(http.StatusOK, "settings", q.T("settings.title"), nil)
}

func (q *request) settingsError(err error) error {
	return q.renderErr(http.StatusUnprocessableEntity, "settings", q.T("settings.title"), nil, err)
}

func oneOf(v string, options ...string) bool {
	for _, o := range options {
		if v == o {
			return true
		}
	}
	return false
}

func (s *Server) saveSettings(q *request) error {
	p := store.Profile{Bio: q.text("bio"), Theme: q.PostFormValue("theme"), Lang: q.PostFormValue("lang"),
		PostAnon: q.PostFormValue("post_as") == "anon"}
	if q.PostFormValue("accent_default") == "" {
		p.Accent = strings.ToLower(q.PostFormValue("accent"))
		if !hexColor.MatchString(p.Accent) {
			return errBadInput
		}
	}
	if !oneOf(p.Theme, "", "system", "light", "dark") || p.Lang != "" && !i18n.Valid(p.Lang) {
		return errBadInput
	}
	if utf8.RuneCountInString(p.Bio) > maxBio {
		return q.settingsError(invalid("error.too_long", maxBio))
	}
	data, err := q.upload("avatar")
	if err != nil {
		return q.settingsError(err)
	}
	if data != nil {
		im, err := q.cropped(data, func(src media.Source, crop *media.Crop) (*media.Image, error) {
			return media.Square(src, store.AvatarSide, crop)
		})
		if err != nil {
			return q.settingsError(imageError(err))
		}
		if err := s.store.SetAvatar(q.Context(), q.user.ID, im); err != nil {
			return err
		}
	} else if q.PostFormValue("avatar_remove") != "" {
		if err := s.store.SetAvatar(q.Context(), q.user.ID, nil); err != nil {
			return err
		}
	}
	if err := s.store.SaveProfile(q.Context(), q.user.ID, p); err != nil {
		return err
	}
	return q.redirect("/settings?ok=saved")
}

func (s *Server) pushSubscribe(q *request) error {
	c, err := q.Cookie(s.cookie)
	if err != nil {
		return errForbidden
	}
	s.push.HandleSubscribe(q.w, q.Request, auth.HashToken(c.Value))
	return nil
}

func (s *Server) changePassword(q *request) error {
	key := "change\x00" + q.user.Name
	if !s.logins.Take(key, loginsPerUserIP) {
		return q.settingsError(invalid("error.login_limit"))
	}
	if !auth.CheckPassword(q.user.PasswordHash, q.PostFormValue("current")) {
		return q.settingsError(invalid("error.password_current"))
	}
	s.logins.Release(key)
	if err := checkPassword(q.PostFormValue("password"), q.PostFormValue("password2")); err != nil {
		return q.settingsError(err)
	}
	if err := s.store.SetPassword(q.Context(), q.user.ID, auth.HashPassword(q.PostFormValue("password"))); err != nil {
		return err
	}
	if err := q.startSession(q.user.ID); err != nil {
		return err
	}
	return q.redirect("/settings?ok=password")
}
