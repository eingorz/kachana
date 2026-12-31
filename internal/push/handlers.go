package push

import (
	"context"
	"html/template"
	"net/http"
	"strings"
)

// Page describes the page being rendered. UserID 0 means nobody is logged in.
type Page struct {
	UserID int64
	CSRF   string // sent back as the form field "csrf"
	Lang   string
	Theme  string // of the user, "light", "dark" or "system"
}

// Head returns the tags every page needs in <head>, logged in or not: a page
// without a user also cancels a subscription left over from the last one.
func (s *Service) Head(ctx context.Context, p Page) (template.HTML, error) {
	in, err := s.Instance(ctx)
	if err != nil {
		return "", err
	}
	return render("head.html", map[string]any{
		"Page": p, "Name": in.Name, "TouchIcon": in.touchIcon(), "Key": s.vapid.public, "Light": lightBG, "Dark": darkBG,
	})
}

// Settings returns the notification section of the settings page.
func (s *Service) Settings(ctx context.Context, p Page) (template.HTML, error) {
	prefs, err := s.Store.Prefs(ctx, p.UserID)
	if err != nil {
		return "", err
	}
	return render("settings.html", map[string]any{"Page": p, "Prefs": prefs, "Lang": p.Lang})
}

func render(name string, data any) (template.HTML, error) {
	var b strings.Builder
	err := tmpl.ExecuteTemplate(&b, name, data)
	return template.HTML(b.String()), err
}

// The handlers below expect the caller to have checked the login and the CSRF
// token, and to have limited the size of the body.

// HandleSubscribe is POST /push/subscribe. Session identifies the login that
// made the request, for SQLStore it is sessions.token_hash.
func (s *Service) HandleSubscribe(w http.ResponseWriter, r *http.Request, session string) {
	sub, err := ParseSubscription(r.PostFormValue("endpoint"), r.PostFormValue("p256dh"), r.PostFormValue("auth"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.finish(w, s.Store.Subscribe(r.Context(), session, sub))
}

// HandleUnsubscribe is POST /push/unsubscribe. Knowing the endpoint is enough:
// it is a secret between the browser and the server.
func (s *Service) HandleUnsubscribe(w http.ResponseWriter, r *http.Request) {
	s.finish(w, s.Store.Unsubscribe(r.Context(), r.PostFormValue("endpoint")))
}

// HandleTest is POST /push/test.
func (s *Service) HandleTest(w http.ResponseWriter, _ *http.Request, user int64) {
	if !s.Test(user) {
		http.Error(w, http.StatusText(http.StatusTooManyRequests), http.StatusTooManyRequests)
		return
	}
	s.finish(w, nil)
}

// HandlePrefs is POST /push/prefs, a plain form that works without JS.
func (s *Service) HandlePrefs(w http.ResponseWriter, r *http.Request, user int64) {
	on := func(k Kind) bool { return r.PostFormValue(string(k)) != "" }
	err := s.Store.SetPrefs(r.Context(), user, Prefs{Replies: on(Reply), Mentions: on(Mention), Threads: on(Thread)})
	if err != nil {
		s.finish(w, err)
		return
	}
	http.Redirect(w, r, "/settings#push", http.StatusSeeOther)
}

func (s *Service) finish(w http.ResponseWriter, err error) {
	if err != nil {
		s.Log.Printf("push: %v", err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
