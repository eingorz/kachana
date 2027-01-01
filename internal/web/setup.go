package web

import (
	"cmp"
	"crypto/subtle"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/eingorz/kachana/internal/auth"
	"github.com/eingorz/kachana/internal/store"
)

// The setup has an account made with the code from the terminal, and then steps
// for the logged-in admin. The code stops working with the account, and
// settings.setup remembers where to continue.
var setupSteps = []string{"account", "look", "mascot", "boards", "invite"}

func stepTitle(step string) string { return "setup.step_" + step }

const (
	setupInviteUses = 20
	setupInviteDays = 7
)

// SetupSteps names all steps for the bar on top.
func (p page) SetupSteps() []setupStepView {
	reached := max(0, slices.Index(setupSteps, p.settings.Setup))
	now := stepIndex(p.Name)
	var out []setupStepView
	for i, s := range setupSteps {
		v := setupStepView{Title: p.T(stepTitle(s)), Current: i == now}
		if i > 0 && i <= reached && i != now {
			v.Href = "/setup/" + s
		}
		out = append(out, v)
	}
	return out
}

type setupStepView struct {
	Title, Href string
	Current     bool
}

// stepIndex is the position of a page called setup or setup-<step>.
func stepIndex(name string) int {
	_, step, _ := strings.Cut(name, "-")
	return max(0, slices.Index(setupSteps, step))
}

func (s *Server) setupOK(q *request) bool {
	code := q.URL.Query().Get("code")
	return subtle.ConstantTimeCompare([]byte(code), []byte(s.setupCode)) == 1
}

// afterSetup is where a link to the setup leads once there is an admin.
func (q *request) afterSetup() error {
	if q.settings.Setup != "" && (q.user == nil || q.user.IsAdmin()) {
		return q.redirect("/setup/" + q.settings.Setup)
	}
	return q.redirect("/")
}

func (s *Server) setupPage(q *request) error {
	if s.ready.Load() {
		return q.afterSetup()
	}
	return q.render(http.StatusOK, "setup", q.T("setup.title"), accountForm{Code: map[bool]string{true: s.setupCode}[s.setupOK(q)]})
}

func (s *Server) setup(q *request) error {
	if s.ready.Load() {
		return q.afterSetup()
	}
	if !s.setupOK(q) {
		return errForbidden
	}
	name := q.text("name")
	err := q.checkName(name)
	if err == nil {
		err = checkPassword(q.PostFormValue("password"), q.PostFormValue("password2"))
	}
	if err != nil {
		return q.renderErr(http.StatusUnprocessableEntity, "setup", q.T("setup.title"), accountForm{Code: s.setupCode, Name: name}, err)
	}
	st := q.settings
	st.Lang, st.AnonName, st.Setup = q.lang, q.T("default.anon_name"), setupSteps[1]
	id, err := s.store.Setup(q.Context(), name, auth.HashPassword(q.PostFormValue("password")), st)
	if errors.Is(err, store.ErrSetupDone) {
		s.ready.Store(true)
		return q.redirect("/login")
	}
	if err != nil {
		return err
	}
	s.ready.Store(true)
	s.log.Print("admin account created")
	if err := q.startSession(id); err != nil {
		return err
	}
	return q.redirect("/setup/" + st.Setup)
}

// checkStep returns the position of the step in the address. Steps that were
// not reached yet and a finished setup lead elsewhere.
func (q *request) checkStep() (n int, elsewhere string, err error) {
	n = slices.Index(setupSteps, q.PathValue("step"))
	if n < 1 {
		return 0, "", errNotFound
	}
	if q.settings.Setup == "" {
		return n, "/", nil
	}
	if n > slices.Index(setupSteps, q.settings.Setup) {
		return n, "/setup/" + q.settings.Setup, nil
	}
	return n, "", nil
}

func (s *Server) setupStep(q *request) error {
	n, elsewhere, err := q.checkStep()
	if err != nil {
		return err
	}
	if elsewhere != "" {
		return q.redirect(elsewhere)
	}
	switch setupSteps[n] {
	case "look":
		return q.showStep("look", q.settings, nil)
	case "mascot":
		return q.showStep("mascot", nil, nil)
	case "boards":
		return q.showSetupBoards(q.boardIdeas(), nil)
	}
	list, err := s.store.Invites(q.Context())
	if err != nil {
		return err
	}
	var v inviteView
	if len(list) > 0 {
		v = inviteView{list[0], s.cfg.Link("/invite/" + list[0].Token)}
	}
	return q.showStep("invite", v, nil)
}

func (q *request) showStep(step string, data any, formErr error) error {
	status := http.StatusOK
	if formErr != nil {
		status = http.StatusUnprocessableEntity
	}
	return q.renderErr(status, "setup-"+step, q.T(stepTitle(step)), data, formErr)
}

func (s *Server) saveSetupStep(q *request) error {
	n, elsewhere, err := q.checkStep()
	if err != nil {
		return err
	}
	if elsewhere != "" {
		return q.redirect(elsewhere)
	}
	switch setupSteps[n] {
	case "look":
		st := q.settings
		text, textErr := q.logoText()
		st.LogoText = text
		if err := cmp.Or(q.readLook(&st), textErr); isFormError(err) {
			return q.showStep("look", st, err)
		} else if err != nil {
			return err
		}
		if err := s.store.SaveSettings(q.Context(), st); err != nil {
			return err
		}
		if err := s.store.SetLogoText(q.Context(), text, text != ""); err != nil {
			return err
		}
	case "mascot":
		if err := q.saveImage(store.BrandMascot); isFormError(err) {
			return q.showStep("mascot", nil, err)
		} else if err != nil {
			return err
		}
	case "boards":
		rows := q.readBoardRows()
		cats, err := pickBoards(rows)
		if err == nil && len(cats) > 0 {
			if err = s.store.AddBoards(q.Context(), cats); errors.Is(err, store.ErrNameTaken) {
				err = invalid("error.slug_taken")
			}
		}
		if isFormError(err) {
			return q.showSetupBoards(rows, err)
		}
		if err != nil {
			return err
		}
	case "invite":
		if q.PostFormValue("create") == "" {
			if err := s.store.SetSetup(q.Context(), ""); err != nil {
				return err
			}
			return q.redirect("/")
		}
	}
	next := setupSteps[min(n+1, len(setupSteps)-1)]
	if next == "invite" {
		// The link is ready when the page opens, but there is only one.
		list, err := s.store.Invites(q.Context())
		if err != nil {
			return err
		}
		if len(list) == 0 {
			if _, err := s.store.NewInvite(q.Context(), q.user.ID, s.store.Now().AddDate(0, 0, setupInviteDays), setupInviteUses); err != nil {
				return err
			}
		}
	}
	// Going back does not lose the steps that are done.
	if n+1 > slices.Index(setupSteps, q.settings.Setup) {
		if err := s.store.SetSetup(q.Context(), next); err != nil {
			return err
		}
	}
	return q.redirect("/setup/" + next)
}

// boardRow is one line of the form with the first boards.
type boardRow struct {
	N                    int
	On                   bool
	Slug, Name, Category string
}

const maxBoardRows = 20

func (q *request) boardIdeas() []boardRow {
	var out []boardRow
	for _, b := range []struct {
		slug, category string
		on             bool
	}{
		{"b", "general", true}, {"foto", "general", true}, {"meme", "general", true},
		{"hry", "hobbies", true}, {"hudba", "hobbies", true}, {"film", "hobbies", true}, {"jidlo", "hobbies", true},
		{"tech", "hobbies", false}, {"sport", "hobbies", false},
	} {
		// "slug Name", because the address is translated too.
		board, category := "setup.board_"+b.slug, "setup.category_"+b.category
		slug, name, _ := strings.Cut(q.T(board), " ")
		out = append(out, boardRow{len(out), b.on, slug, name, q.T(category)})
	}
	for range 3 {
		out = append(out, boardRow{N: len(out), On: true})
	}
	return out
}

func (q *request) readBoardRows() []boardRow {
	var out []boardRow
	for i := range maxBoardRows {
		n := strconv.Itoa(i)
		if !q.PostForm.Has("slug" + n) {
			break
		}
		out = append(out, boardRow{i, q.PostFormValue("on"+n) != "", cleanSlug(q.PostFormValue("slug" + n)),
			strings.TrimSpace(q.PostFormValue("name" + n)), strings.TrimSpace(q.PostFormValue("category" + n))})
	}
	return out
}

// pickBoards checks the ticked rows and groups them into categories.
func pickBoards(rows []boardRow) ([]store.Category, error) {
	var out []store.Category
	seen := map[string]bool{}
	for _, r := range rows {
		if !r.On || r.Slug == "" && r.Name == "" {
			continue
		}
		if !store.ValidSlug(r.Slug) {
			return nil, invalid("error.slug")
		}
		if seen[r.Slug] {
			return nil, invalid("error.slug_taken")
		}
		seen[r.Slug] = true
		name, err := oneLine(r.Name, 60)
		if err != nil {
			return nil, err
		}
		category, err := oneLine(r.Category, 40)
		if err != nil {
			return nil, invalid("setup.no_category", r.Slug)
		}
		i := slices.IndexFunc(out, func(c store.Category) bool { return c.Name == category })
		if i < 0 {
			i = len(out)
			out = append(out, store.Category{Name: category})
		}
		out[i].Boards = append(out[i].Boards, store.Board{Slug: r.Slug, Name: name, ThreadLimit: 100})
	}
	return out, nil
}

// showSetupBoards offers the first boards, or shows the ones that exist.
func (q *request) showSetupBoards(rows []boardRow, formErr error) error {
	cats, err := q.s.store.Categories(q.Context())
	if err != nil {
		return err
	}
	return q.showStep("boards", struct {
		Rows   []boardRow
		Have   []store.Category
		Import string
	}{rows, cats, q.s.ImportCommand}, formErr)
}
