package web

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/eingorz/kachana/internal/css"
	"github.com/eingorz/kachana/internal/i18n"
	"github.com/eingorz/kachana/internal/media"
	"github.com/eingorz/kachana/internal/store"
)

const (
	maxRules    = 10000
	maxLogoText = 40 // as long as the name
)

// logoText reads the text that stands for the logo: one line of what can be
// seen. Empty means none.
func (q *request) logoText() (string, error) {
	text := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(q.PostFormValue("logo_text"), ""))
	text = strings.Join(strings.Fields(text), " ")
	if !strings.ContainsFunc(text, func(r rune) bool { return unicode.IsGraphic(r) && !unicode.Is(unicode.M, r) && r != ' ' }) {
		return "", nil
	}
	if utf8.RuneCountInString(text) > maxLogoText {
		return text, invalid("error.too_long", maxLogoText)
	}
	return text, nil
}

// LogoText is the text in place of the logo and of the name, or "".
func (p page) LogoText() string {
	if p.settings.LogoOn {
		return p.settings.LogoText
	}
	return ""
}

// wordmarkPart draws a text for the preview while it is being written.
func (s *Server) wordmarkPart(q *request) error {
	q.Form = nil
	q.PostForm = url.Values{"logo_text": {q.URL.Query().Get("text")}}
	text, err := q.logoText()
	if err != nil {
		return errBadInput
	}
	return q.renderPart(http.StatusOK, "wordmark", cmp.Or(text, q.settings.Name))
}

func brandURL(name, version string) string { return "/brand/" + name + "?v=" + version }

// brandFile serves the uploaded look, also to people who are not logged in:
// the login page and the icon on a phone need it.
func (s *Server) brandFile(w http.ResponseWriter, r *http.Request) {
	data, mime, version, err := s.store.BrandFile(r.Context(), r.PathValue("name"))
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.log.Printf("%s: %v", r.URL.Path, err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "no-cache")
	if r.URL.Query().Get("v") == version {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	w.Write(data)
}

// Size of the logo on the main page.
const (
	logoWidth, logoHeight           = 860, 220
	phoneLogoWidth, phoneLogoHeight = 600, 150
)

func fitWidth(a store.Asset, w, h int) int {
	return max(1, min(a.Width, w, a.Width*h/max(1, a.Height)))
}

// brandCSS paints outlines in the colour of the text and gives the logo its
// size; the CSP allows no inline styles.
func (s *Server) brandCSS(w http.ResponseWriter, r *http.Request) {
	st, err := s.store.Settings(r.Context())
	if err != nil {
		s.log.Printf("%s: %v", r.URL.Path, err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	if r.URL.Query().Get("v") == s.brandVersion(st) {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	mask := func(name, url, at string) {
		m := `url("` + url + `") ` + at + ` / contain no-repeat`
		fmt.Fprintf(w, ".tint-%s{-webkit-mask:%s;mask:%s}\n", name, m, m)
	}
	if a := st.Brand.Logo; a.Set() {
		fmt.Fprintf(w, ".logo{aspect-ratio:%d/%d}\n.hero .logo{width:%dpx}\n@media (max-width:760px){.hero .logo{width:%dpx}}\n",
			a.Width, a.Height, fitWidth(a, logoWidth, logoHeight), fitWidth(a, phoneLogoWidth, phoneLogoHeight))
		if a.Outline {
			mask("logo", brandURL("logo", a.Version), "left center")
		}
	}
	if a := st.Brand.Mascot; a.Outline {
		mask("mascot", brandURL("mascot", a.Version), "center bottom")
	}
}

// brandVersion changes whenever /brand.css does.
func (s *Server) brandVersion(st store.Settings) string {
	v := s.version
	for _, a := range []store.Asset{st.Brand.Logo, st.Brand.Mascot} {
		v += "-" + a.Version
		if a.Outline {
			v += "o"
		}
	}
	return v
}

func (p page) BrandVersion() string { return p.s.brandVersion(p.settings) }

// CustomCSS is the address of the admin's stylesheet, or "". The page where it
// is turned off, the login that leads there and the setup never use it.
func (p page) CustomCSS() string {
	a := p.settings.Brand.CSS
	if !a.Set() || p.settings.CSSOff || strings.HasPrefix(p.Path(), "/admin/instance") || strings.HasPrefix(p.Path(), "/setup") {
		return ""
	}
	if f, ok := p.Data.(accountForm); ok && strings.HasPrefix(f.Next, "/admin/instance") {
		return ""
	}
	return brandURL("css", a.Version)
}

// BrandUse is the choice made for the logo, the mascot or the icon.
func (p page) BrandUse(kind string) string {
	a := map[string]store.Asset{store.BrandLogo: p.settings.Brand.Logo, store.BrandMascot: p.settings.Brand.Mascot, store.BrandIcon: p.settings.Brand.Icon}[kind]
	switch {
	case kind == store.BrandMascot && p.settings.MascotOff:
		return "off"
	case kind == store.BrandLogo && p.LogoText() != "":
		return "text"
	case !a.Set():
		return "default"
	case a.Outline:
		return "outline"
	case a.Invert != "":
		return "invert"
	}
	return "colour"
}

// InvertTheme is what is chosen about the theme with turned over colours.
func (p page) InvertTheme(kind string) string {
	a := p.settings.Brand.Logo
	if kind == store.BrandMascot {
		a = p.settings.Brand.Mascot
	}
	if a.Chosen {
		return a.Invert
	}
	return "auto"
}

// BrandPicture is the address of the uploaded logo or mascot, or "".
func (p page) BrandPicture(kind string) string {
	a := p.settings.Brand.Logo
	if kind == store.BrandMascot {
		a = p.settings.Brand.Mascot
	}
	if !a.Set() {
		return ""
	}
	return brandURL(kind, a.Version)
}

// Settings of the instance

type instanceData struct {
	store.Settings
	CSS string
}

func (s *Server) instancePage(q *request) error { return q.showInstance(q.settings, nil, nil) }

// showInstance takes the stylesheet that was refused, or nil for the saved one.
func (q *request) showInstance(st store.Settings, text *string, formErr error) error {
	d := instanceData{Settings: st}
	if text != nil {
		d.CSS = *text
	} else if st.Brand.CSS.Set() {
		b, _, _, err := q.s.store.BrandFile(q.Context(), store.BrandCSS)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		d.CSS = string(b)
	}
	status := http.StatusOK
	if formErr != nil {
		status = http.StatusUnprocessableEntity
	}
	return q.renderErr(status, "instance", q.T("instance.title"), d, formErr)
}

// readLook takes the name, colours and language from the form. What is wrong
// for the person to fix is a formError.
func (q *request) readLook(st *store.Settings) error {
	st.Accent, st.Theme, st.Lang = strings.ToLower(q.PostFormValue("accent")), q.PostFormValue("theme"), q.PostFormValue("lang")
	if !hexColor.MatchString(st.Accent) || !oneOf(st.Theme, "system", "light", "dark") || !i18n.Valid(st.Lang) {
		return errBadInput
	}
	// Both are read first, so that a mistake in one does not lose the other.
	var err, anonErr error
	st.Name, err = q.line("name", 40)
	if st.AnonName, anonErr = q.line("anon_name", 40); err != nil || anonErr != nil {
		return cmp.Or(err, anonErr)
	}
	// Nobody may look like the anonymous author.
	if _, err := q.s.store.UserByName(q.Context(), st.AnonName); err == nil {
		return invalid("error.name_taken")
	} else if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	return nil
}

func isFormError(err error) bool {
	var fe formError
	return errors.As(err, &fe)
}

func (s *Server) saveInstance(q *request) error {
	st := q.settings
	st.Rules = q.text("rules")
	err := q.readLook(&st)
	if err == nil && utf8.RuneCountInString(st.Rules) > maxRules {
		err = invalid("error.too_long", maxRules)
	}
	if err == nil && q.PostForm.Has("video_mb") {
		var n int
		if n, err = q.number("video_mb", 1, store.MaxVideoMB); err == nil {
			st.VideoMB = strconv.Itoa(n)
		}
	}
	if isFormError(err) {
		return q.showInstance(st, nil, err)
	}
	if err != nil {
		return err
	}
	if err := s.store.SaveSettings(q.Context(), st); err != nil {
		return err
	}
	return q.redirect("/admin/instance?ok=saved")
}

// saveBrand handles the logo, the mascot, the icon and the stylesheet.
func (s *Server) saveBrand(q *request) error {
	kind := q.PathValue("kind")
	var err error
	switch kind {
	case store.BrandCSS:
		text := q.PostFormValue("css")
		if err = q.saveCSS(text); isFormError(err) {
			return q.showInstance(q.settings, &text, err)
		}
	case store.BrandLogo, store.BrandMascot, store.BrandIcon:
		if err = q.saveImage(kind); isFormError(err) {
			st := q.settings
			if kind == store.BrandLogo {
				st.LogoText = q.PostFormValue("logo_text") // what was typed stays
			}
			return q.showInstance(st, nil, err)
		}
	default:
		return errNotFound
	}
	if err != nil {
		return err
	}
	return q.redirect("/admin/instance?ok=saved#" + kind)
}

func (q *request) saveCSS(text string) error {
	text, err := css.Check(text)
	var bad *css.Error
	if errors.As(err, &bad) {
		switch bad.Reason {
		case css.TooLong:
			return invalid(string(bad.Reason), css.MaxBytes/1000)
		case css.Syntax:
			return invalid(string(bad.Reason), bad.Line, cmp.Or(bad.What, "?"))
		}
		return invalid(string(bad.Reason), bad.Line, bad.What)
	}
	if err != nil {
		return err
	}
	var files map[string]media.File
	if strings.TrimSpace(text) != "" {
		files = map[string]media.File{store.BrandCSS: {Data: []byte(text), Mime: "text/css; charset=utf-8"}}
	}
	if err := q.s.store.SetBrand(q.Context(), store.BrandCSS, files, store.Paint{}); err != nil {
		return err
	}
	return q.s.store.SetCSSOff(q.Context(), q.PostFormValue("on") == "")
}

// saveImage follows the choice in "use". An image that is already there can
// change the way it is used without a new upload.
func (q *request) saveImage(kind string) (failed error) {
	ctx, st := q.Context(), q.s.store
	use := q.PostFormValue("use")
	data, err := q.upload("image")
	if err != nil {
		return err
	}
	if kind == store.BrandLogo {
		text, err := q.logoText()
		if use == "text" && err != nil {
			return err
		}
		if err != nil || !q.PostForm.Has("logo_text") {
			text = q.settings.LogoText
		}
		if use == "text" && text != "" {
			if data != nil {
				return invalid("error.brand_use")
			}
			return st.SetLogoText(ctx, text, true)
		}
		if use == "text" {
			use = "default" // nothing was written
		}
		// Only once the rest is saved, so that a mistake changes nothing.
		defer func() {
			if failed == nil {
				failed = st.SetLogoText(ctx, text, false)
			}
		}()
	}
	own := oneOf(use, "outline", "colour", "invert")
	theme := cmp.Or(q.PostFormValue("invert"), "auto")
	switch {
	case !own && use != "default" && (use != "off" || kind != store.BrandMascot), use != "colour" && own && kind == store.BrandIcon,
		!oneOf(theme, "auto", "dark", "light"):
		return errBadInput
	case !own && data != nil:
		return invalid("error.brand_use")
	case use == "off":
		return st.SetMascotOff(ctx, true)
	}
	var files map[string]media.File
	paint := store.Paint{Outline: use == "outline"}
	if own && kind == store.BrandIcon {
		if data == nil {
			if q.settings.Brand.Icon.Set() {
				return nil
			}
			return invalid("error.brand_pick")
		}
		if files, err = processed(q, data, media.Icons); err != nil {
			return brandError(err)
		}
	} else if own {
		f, err := q.brandPicture(kind, data, paint.Outline)
		if err != nil {
			return err
		}
		files = map[string]media.File{kind: f}
		if use == "invert" {
			paint.Invert, paint.Chosen = theme, theme != "auto"
			if theme == "auto" {
				dark, err := processed(q, bytes.NewReader(f.Data), media.Dark)
				if err != nil {
					return brandError(err)
				}
				paint.Invert = map[bool]string{true: "dark", false: "light"}[dark]
			}
		}
	}
	if err := st.SetBrand(ctx, kind, files, paint); err != nil {
		return err
	}
	if kind == store.BrandMascot {
		return st.SetMascotOff(ctx, false)
	}
	return nil
}

// brandPicture prepares an upload. Without one it returns the file that is there,
// which has been through this already.
func (q *request) brandPicture(kind string, data media.Source, outline bool) (media.File, error) {
	if data == nil {
		now, mime, _, err := q.s.store.BrandFile(q.Context(), kind)
		if errors.Is(err, store.ErrNotFound) {
			return media.File{}, invalid("error.brand_pick")
		}
		if err != nil {
			return media.File{}, err
		}
		a := map[string]store.Asset{store.BrandLogo: q.settings.Brand.Logo, store.BrandMascot: q.settings.Brand.Mascot}[kind]
		if !outline {
			return media.File{Data: now, Mime: mime, Width: a.Width, Height: a.Height}, nil
		}
		data = bytes.NewReader(now)
	}
	f, err := processed(q, data, func(src media.Source) (media.File, error) { return media.Brand(src, outline) })
	if err != nil {
		err = brandError(err)
	}
	return f, err
}

func brandError(err error) error {
	if errors.Is(err, media.ErrType) {
		return invalid("error.brand_type")
	}
	return imageError(err)
}
