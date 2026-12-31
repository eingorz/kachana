package push

import (
	"context"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

func get(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRecorder()
	h.ServeHTTP(r, httptest.NewRequest("GET", path, nil))
	return r
}

func TestManifestFollowsSettings(t *testing.T) {
	w := newWorld(t)
	in := Instance{Name: "Rybník", Lang: "cs", Accent: "#0e9f6e", Theme: "dark"}
	w.service.Instance = func(context.Context) (Instance, error) { return in, nil }
	h := w.service.Public()
	read := func() (m manifest) {
		r := get(t, h, "/manifest.webmanifest")
		if r.Code != 200 || r.Header().Get("Content-Type") != "application/manifest+json" {
			t.Fatalf("%d %s", r.Code, r.Header().Get("Content-Type"))
		}
		if err := json.Unmarshal(r.Body.Bytes(), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	m := read()
	if m.Name != "Rybník" || m.ShortName != "Rybník" || m.Theme != "#0e9f6e" || m.Background != darkBG || m.Lang != "cs" || m.Display != "standalone" {
		t.Errorf("%+v", m)
	}
	purposes := map[string]bool{}
	for _, i := range m.Icons {
		purposes[i.Purpose+i.Sizes] = true
		r := get(t, h, i.Src)
		c, err := png.DecodeConfig(r.Body)
		if err != nil || i.Sizes != sizes(c.Width, c.Height) {
			t.Errorf("%s: %dx%d, %v", i.Src, c.Width, c.Height, err)
		}
	}
	if len(purposes) != 4 {
		t.Errorf("icons %v", purposes)
	}

	oldWorker := get(t, h, "/sw.js").Body.String()
	in.Name, in.Theme, in.Icons = `Husy "&" <script>`, "light", []Icon{{"/brand/icon.png", "512x512", "image/png", "any"}}
	m = read()
	if m.Name != in.Name || m.Background != lightBG || len(m.Icons) != 1 || m.Icons[0].Src != "/brand/icon.png" {
		t.Errorf("after the change: %+v", m)
	}
	if get(t, h, "/sw.js").Body.String() == oldWorker {
		t.Error("the service worker would keep the old offline page")
	}
	if msg := newMessage(Event{}, Reply, in, "cs"); msg.Icon != "/brand/icon.png" || !strings.HasPrefix(msg.Title, in.Name) {
		t.Errorf("%+v", msg)
	}
}

func sizes(w, h int) string {
	b, _ := json.Marshal([]int{w, h})
	return strings.Replace(strings.Trim(string(b), "[]"), ",", "x", 1)
}

func TestPublicFiles(t *testing.T) {
	w := newWorld(t)
	h := w.service.Public()
	for name, contentType := range assets {
		r := get(t, h, assetURL(name))
		if r.Code != 200 || r.Header().Get("Content-Type") != contentType || !strings.Contains(r.Header().Get("Cache-Control"), "immutable") {
			t.Errorf("%s: %d %v", name, r.Code, r.Header())
		}
	}
	for _, p := range []string{"/pwa/head.html", "/pwa/icon.svg", "/pwa/sw.js", "/pwa/..%2fpwa.go", "/pwa/"} {
		if r := get(t, h, p); r.Code != 404 {
			t.Errorf("%s: %d", p, r.Code)
		}
	}
	if js := get(t, h, "/sw.js").Body.String(); strings.Contains(js, "/*CONFIG*/") {
		t.Error("service worker has no config")
	}
}

// The CSP of the site allows no inline scripts, handlers or styles.
func TestNothingInline(t *testing.T) {
	w := newWorld(t)
	inline := regexp.MustCompile(`(?i)<script(?:>|\s[^>]*>[^<])|<style|\sstyle=|\son[a-z]+=|javascript:`)
	for _, lang := range []string{"cs", "en"} {
		p := Page{UserID: alice, CSRF: "tok", Lang: lang, Theme: "system"}
		head, err := w.service.Head(t.Context(), p)
		if err != nil {
			t.Fatal(err)
		}
		settings, err := w.service.Settings(t.Context(), p)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(head), `data-key="`+w.service.vapid.public+`"`) {
			t.Error("key missing in head")
		}
		for _, html := range []string{string(head), string(settings), get(t, w.service.Public(), "/offline").Body.String()} {
			if m := inline.FindString(html); m != "" {
				t.Errorf("inline code %q in\n%s", m, html)
			}
		}
	}
	if head, _ := w.service.Head(t.Context(), Page{}); !strings.Contains(string(head), `data-user=""`) {
		t.Errorf("signed out: %s", head)
	}
}

func TestHandlers(t *testing.T) {
	w := newWorld(t)
	post := func(h func(http.ResponseWriter, *http.Request), form url.Values) int {
		r := httptest.NewRequest("POST", "/", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		h(rec, r)
		return rec.Code
	}
	subscribe := func(rw http.ResponseWriter, r *http.Request) { w.service.HandleSubscribe(rw, r, "s1") }
	form := url.Values{"endpoint": {"https://push.example/x"}, "p256dh": {b64.EncodeToString(w.keys["/1"].PublicKey().Bytes())}, "auth": {b64.EncodeToString(w.auth)}}
	if c := post(subscribe, form); c != http.StatusNoContent {
		t.Errorf("subscribe: %d", c)
	}
	if d, _ := w.store.Devices(t.Context(), alice); len(d) != 1 || d[0].Endpoint != "https://push.example/x" {
		t.Errorf("devices: %v", d)
	}
	form.Set("endpoint", "http://127.0.0.1/")
	if c := post(subscribe, form); c != http.StatusBadRequest {
		t.Errorf("bad endpoint: %d", c)
	}
	if c := post(w.service.HandleUnsubscribe, url.Values{"endpoint": {"https://push.example/x"}}); c != http.StatusNoContent {
		t.Errorf("unsubscribe: %d", c)
	}
	if d, _ := w.store.Devices(t.Context(), alice); len(d) != 0 {
		t.Errorf("devices: %v", d)
	}
	prefs := func(rw http.ResponseWriter, r *http.Request) { w.service.HandlePrefs(rw, r, alice) }
	if c := post(prefs, url.Values{"thread": {"1"}}); c != http.StatusSeeOther {
		t.Errorf("prefs: %d", c)
	}
	if p, _ := w.store.Prefs(t.Context(), alice); p != (Prefs{Threads: true}) {
		t.Errorf("prefs: %+v", p)
	}
	test := func(rw http.ResponseWriter, r *http.Request) { w.service.HandleTest(rw, r, bob) }
	if a, b := post(test, nil), post(test, nil); a != http.StatusNoContent || b != http.StatusTooManyRequests {
		t.Errorf("test: %d, %d", a, b)
	}
	w.wait("test message", func() bool { return len(w.deliveries("/2")) == 1 })
}

// Runs the real scripts against a fake browser; see testdata.
func TestScripts(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	w := newWorld(t)
	cmd := exec.Command(node, "--test", "testdata/scripts.test.mjs")
	cmd.Env = append(cmd.Environ(), "SW="+get(t, w.service.Public(), "/sw.js").Body.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}
