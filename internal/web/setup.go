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
		rows, changed := q.readPicked()
		if changed {
			return q.showSetupBoards(rows, nil)
		}
		cats, err := pickBoards(rows)
		if err == nil && len(cats) > 0 {
			if err = s.store.AddBoards(q.Context(), cats); errors.Is(err, store.ErrNameTaken) {
				err = invalid("error.slug_taken_one")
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

// pickedCategory and pickedBoard are parts of the form with the first boards.
// Nothing exists until it is sent, so they are numbered by the page.
type pickedCategory struct {
	N     int
	Name  string
	Mover mover
	Rows  []pickedBoard
	New   bool // just added
}

type pickedBoard struct {
	N          int
	On         bool
	Slug, Name string
	Mover      mover
	New        bool
}

const maxPicked = 100 // boards and categories together

func (q *request) boardIdeas() []pickedCategory {
	out := []pickedCategory{{Name: q.T("setup.category_general")}, {N: 1, Name: q.T("setup.category_hobbies")}}
	for i, b := range []struct {
		slug     string
		category int
		on       bool
	}{
		{"b", 0, true}, {"foto", 0, true}, {"meme", 0, true},
		{"hry", 1, true}, {"hudba", 1, true}, {"film", 1, true}, {"jidlo", 1, true}, {"tech", 1, false}, {"sport", 1, false},
	} {
		// "slug Name", because the address is translated too.
		key := "setup.board_" + b.slug
		slug, name, _ := strings.Cut(q.T(key), " ")
		out[b.category].Rows = append(out[b.category].Rows, pickedBoard{N: i, On: b.on, Slug: slug, Name: name})
	}
	return out
}

// readPicked reads the form. The fields called item give the order, as in
// store.BoardOrder, and the number of an item is a part of the names of its
// other fields. The form has buttons that only change it: they report changed.
func (q *request) readPicked() (out []pickedCategory, changed bool) {
	order, seen, free := []string{}, map[string]bool{}, 0
	for _, item := range q.PostForm["item"] {
		n, err := strconv.Atoi(strings.TrimLeft(item, "bc"))
		if err != nil || n < 0 || n > 1e6 || seen[item] || item != "b"+strconv.Itoa(n) && item != "c"+strconv.Itoa(n) ||
			len(order) == 0 && item[0] != 'c' || len(order) == maxPicked {
			continue
		}
		order, free, seen[item] = append(order, item), max(free, n+1), true
	}
	if q.PostForm.Has("up") || q.PostForm.Has("down") {
		order, _ = q.shifted(order)
		changed = true
	}
	added := ""
	if to := q.PostFormValue("add"); to != "" && len(order) < maxPicked-1 {
		if added = "b" + strconv.Itoa(free); to == "category" {
			order = append(order, "c"+strconv.Itoa(free), added)
		} else if i := slices.Index(order, to); i >= 0 {
			for i++; i < len(order) && order[i][0] != 'c'; i++ {
			}
			order = slices.Insert(order, i, added)
		}
	}
	for _, item := range order {
		n, _ := strconv.Atoi(item[1:])
		if item[0] == 'c' {
			out = append(out, pickedCategory{N: n, Name: strings.TrimSpace(q.PostFormValue("category" + item[1:])), New: added == "b"+item[1:]})
			continue
		}
		c := &out[len(out)-1]
		c.Rows = append(c.Rows, pickedBoard{N: n, On: item == added || q.PostFormValue("on"+item[1:]) != "", New: item == added && !c.New,
			Slug: cleanSlug(q.PostFormValue("slug" + item[1:])), Name: strings.TrimSpace(q.PostFormValue("name" + item[1:]))})
	}
	return out, changed || q.PostForm.Has("add")
}

// pickBoards checks the ticked rows. Categories without any are left out.
func pickBoards(picked []pickedCategory) ([]store.Category, error) {
	var out []store.Category
	seen := map[string]bool{}
	for _, c := range picked {
		for _, r := range c.Rows {
			if !r.On || r.Slug == "" && r.Name == "" {
				continue
			}
			if r.Slug == "" {
				if r.Slug = slugFrom(r.Name); r.Slug == "" {
					return nil, invalid("error.slug_empty")
				}
			}
			if !store.ValidSlug(r.Slug) {
				return nil, invalid("error.slug")
			}
			if seen[r.Slug] {
				return nil, invalid("error.slug_taken", "/"+r.Slug+"/")
			}
			seen[r.Slug] = true
			name, err := oneLine(r.Name, 60)
			if err != nil {
				return nil, err
			}
			category, err := oneLine(c.Name, 40)
			if err != nil {
				return nil, invalid("setup.no_category", r.Slug)
			}
			i := slices.IndexFunc(out, func(c store.Category) bool { return c.Name == category })
			if i < 0 {
				i = len(out)
				out = append(out, store.Category{Name: category})
			}
			out[i].Boards = append(out[i].Boards, store.Board{Slug: r.Slug, Name: name, ThreadLimit: defaultThreadLimit})
		}
	}
	return out, nil
}

// showSetupBoards offers the first boards, or shows the ones that exist.
func (q *request) showSetupBoards(rows []pickedCategory, formErr error) error {
	cats, err := q.s.store.Categories(q.Context())
	if err != nil {
		return err
	}
	for i := range rows {
		c := &rows[i]
		c.Mover = mover{"c" + strconv.Itoa(c.N), c.Name, i == 0, i == len(rows)-1}
		for j := range c.Rows {
			b := &c.Rows[j]
			b.Mover = mover{"b" + strconv.Itoa(b.N), b.Name, i == 0 && j == 0, i == len(rows)-1 && j == len(c.Rows)-1}
		}
	}
	return q.showStep("boards", struct {
		Rows   []pickedCategory
		Have   []store.Category
		Import string
	}{rows, cats, q.s.ImportCommand}, formErr)
}
