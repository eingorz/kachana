package push

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"html/template"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

//go:generate rsvg-convert -w 192 -h 192 -o pwa/icons/icon-192.png pwa/icons/icon.svg
//go:generate rsvg-convert -w 512 -h 512 -o pwa/icons/icon-512.png pwa/icons/icon.svg
//go:generate rsvg-convert -w 192 -h 192 -o pwa/icons/maskable-192.png pwa/icons/maskable.svg
//go:generate rsvg-convert -w 512 -h 512 -o pwa/icons/maskable-512.png pwa/icons/maskable.svg
//go:generate rsvg-convert -w 180 -h 180 -o pwa/icons/apple-touch-icon.png pwa/icons/maskable.svg
//go:generate rsvg-convert -w 96 -h 96 -o pwa/icons/badge-96.png pwa/icons/badge.svg

// The icons are temporary; replacing the files is enough.
//
//go:embed pwa
var files embed.FS

var tmpl = template.Must(template.New("").Funcs(template.FuncMap{"t": text, "asset": assetURL}).ParseFS(files, "pwa/*.html"))

// version changes with any file, so browsers may cache them forever.
var version = func() string {
	h := sha256.New()
	fs.WalkDir(files, "pwa", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			b, _ := files.ReadFile(p)
			h.Write([]byte(p))
			h.Write(b)
		}
		return nil
	})
	return hex.EncodeToString(h.Sum(nil))[:12]
}()

// Files under /pwa/. Nothing else is served from the embedded directory.
var assets = map[string]string{
	"push.js":              "text/javascript; charset=utf-8",
	"offline.css":          "text/css; charset=utf-8",
	"icon-192.png":         "image/png",
	"icon-512.png":         "image/png",
	"maskable-192.png":     "image/png",
	"maskable-512.png":     "image/png",
	"apple-touch-icon.png": "image/png",
	"badge-96.png":         "image/png",
}

func assetURL(name string) string { return "/pwa/" + name + "?v=" + version }

func readAsset(name string) ([]byte, error) {
	if path.Ext(name) == ".png" {
		name = "icons/" + name
	}
	return files.ReadFile("pwa/" + name)
}

// Instance is the part of the instance settings that shows up in the app.
type Instance struct {
	Name     string
	AnonName string // "Anonymous duck", the number is added
	Lang     string // "cs" or "en"
	Accent   string // "#rrggbb"
	Theme    string // "light", "dark" or "system"
	// Icons replaces the built-in ones. They must load without a login. The
	// first is also used in notifications.
	Icons []Icon
	// TouchIcon is for the iPhone, Badge for the status bar of Android. They
	// belong to Icons; without them the first icon and no badge is used.
	TouchIcon, Badge string
}

// Icon is an entry of the manifest.
type Icon struct {
	Src     string `json:"src"`
	Sizes   string `json:"sizes"`
	Type    string `json:"type"`
	Purpose string `json:"purpose"` // "any" or "maskable"
}

func (in Instance) icons() []Icon {
	if len(in.Icons) > 0 {
		return in.Icons
	}
	return []Icon{
		{assetURL("icon-192.png"), "192x192", "image/png", "any"},
		{assetURL("icon-512.png"), "512x512", "image/png", "any"},
		{assetURL("maskable-192.png"), "192x192", "image/png", "maskable"},
		{assetURL("maskable-512.png"), "512x512", "image/png", "maskable"},
	}
}

func (in Instance) icon() string { return in.icons()[0].Src }

func (in Instance) badge() string {
	if len(in.Icons) > 0 {
		return in.Badge
	}
	return assetURL("badge-96.png")
}

func (in Instance) touchIcon() string {
	if in.TouchIcon != "" {
		return in.TouchIcon
	}
	if len(in.Icons) > 0 {
		return in.icon()
	}
	return assetURL("apple-touch-icon.png")
}

const (
	lightBG = "#fafaf6"
	darkBG  = "#000000"
)

func background(theme string) string {
	if theme == "dark" {
		return darkBG
	}
	return lightBG
}

type manifest struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	ShortName  string `json:"short_name"`
	Lang       string `json:"lang"`
	StartURL   string `json:"start_url"`
	Scope      string `json:"scope"`
	Display    string `json:"display"`
	Background string `json:"background_color"`
	Theme      string `json:"theme_color"`
	Icons      []Icon `json:"icons"`
}

func (in Instance) manifest() manifest {
	return manifest{
		ID: "/", Name: in.Name, ShortName: in.Name, Lang: in.Lang,
		StartURL: "/", Scope: "/", Display: "standalone",
		Background: background(in.Theme), Theme: in.Accent, Icons: in.icons(),
	}
}

// PublicPaths are the patterns to serve with Public, without a login.
var PublicPaths = []string{"GET /manifest.webmanifest", "GET /sw.js", "GET /offline", "GET /pwa/{file}"}

// Public serves the manifest, service worker, offline page and static files.
// None of them depends on who is asking.
func (s *Service) Public() http.Handler {
	mux := http.NewServeMux()
	dynamic := func(contentType string, make func(Instance) ([]byte, error)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			in, err := s.Instance(r.Context())
			var b []byte
			if err == nil {
				b, err = make(in)
			}
			if err != nil {
				s.Log.Printf("push: %s: %v", r.URL.Path, err)
				http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", contentType)
			w.Header().Set("Cache-Control", "no-cache")
			w.Write(b)
		}
	}
	mux.HandleFunc(PublicPaths[0], dynamic("application/manifest+json", func(in Instance) ([]byte, error) {
		return json.Marshal(in.manifest())
	}))
	mux.HandleFunc(PublicPaths[1], dynamic("text/javascript; charset=utf-8", serviceWorker))
	mux.HandleFunc(PublicPaths[2], dynamic("text/html; charset=utf-8", offlinePage))
	mux.HandleFunc(PublicPaths[3], func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("file")
		contentType, ok := assets[name]
		b, err := readAsset(name)
		if !ok || err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Cache-Control", "public, max-age=3600")
		if r.URL.Query().Get("v") == version {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b))
	})
	return mux
}

func offlinePage(in Instance) ([]byte, error) {
	var b bytes.Buffer
	err := tmpl.ExecuteTemplate(&b, "offline.html", in)
	return b.Bytes(), err
}

// serviceWorker fills in the script. The cache is named after the offline
// page, so a renamed instance makes browsers fetch the page again.
func serviceWorker(in Instance) ([]byte, error) {
	page, err := offlinePage(in)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(append(page, version...))
	conf, err := json.Marshal(map[string]any{
		"cache":   "offline-" + hex.EncodeToString(sum[:6]),
		"page":    "/offline",
		"files":   []string{"/offline", assetURL("offline.css")},
		"title":   in.Name,
		"message": text(in.Lang, "title.fallback"),
		"icon":    in.icon(),
		"badge":   in.badge(),
	})
	if err != nil {
		return nil, err
	}
	js, err := files.ReadFile("pwa/sw.js")
	return []byte(strings.Replace(string(js), "/*CONFIG*/ null", string(conf), 1)), err
}
