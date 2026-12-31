package web

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/eingorz/kachana/internal/store"
)

func videoSample(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("../video/testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

var fileRe = regexp.MustCompile(`/file/[\w-]{32}`)

func TestVideoUpload(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.board("b", "10")
	guest := e.client()

	for name, mime := range map[string]string{"h264_aac.mp4": "video/mp4", "h264_aac_keys.mp4": "video/mp4", "vp9_opus.webm": "video/webm", "vp8_vorbis.webm": "video/webm"} {
		original := videoSample(t, name)
		if !strings.Contains(original, "secret-title") {
			t.Fatalf("%s: the sample has nothing to hide", name)
		}
		id := admin.thread("b", "@image", original, "@poster", picture(96, 64))
		page := admin.get("/t/" + id).body
		contains(t, page, "<video", "controls")
		link := fileRe.FindString(article(t, page, id))
		r := admin.must(admin.get(link), 200)
		if r.header.Get("Content-Type") != mime {
			t.Errorf("%s: type %q", name, r.header.Get("Content-Type"))
		}
		for _, secret := range []string{"12.3456", "65.4321", "secret-title", "loci", "ISO6709"} {
			if strings.Contains(r.body, secret) {
				t.Errorf("%s: %q is still in the served file", name, secret)
			}
		}
		if r = admin.must(admin.get(link+"?thumb"), 200); r.header.Get("Content-Type") != "image/jpeg" {
			t.Errorf("%s: preview type %q", name, r.header.Get("Content-Type"))
		}
		req, _ := http.NewRequest("GET", e.srv.URL+link, nil)
		req.Header.Set("Range", "bytes=4-7")
		if r = admin.must(admin.do(req), 206); len(r.body) != 4 {
			t.Errorf("%s: range has %d bytes", name, len(r.body))
		}
		if l := guest.must(guest.get(link), 303).location; !strings.HasPrefix(l, "/login") {
			t.Errorf("%s: served without a login", name)
		}
	}

	// Without a usable preview there is a substitute.
	for _, poster := range []string{"", "nonsense"} {
		id := admin.thread("b", "@image", videoSample(t, "h264_aac.mp4"), "@poster", poster)
		r := admin.must(admin.get(fileRe.FindString(article(t, admin.get("/t/"+id).body, id))+"?thumb"), 200)
		if !strings.HasPrefix(r.header.Get("Content-Type"), "image/svg") {
			t.Errorf("substitute preview has type %q", r.header.Get("Content-Type"))
		}
	}
	n := func() int {
		m, _ := filepath.Glob(filepath.Join(e.dir, "uploads", "*", "*"))
		return len(m)
	}
	before := n()
	contains(t, admin.must(admin.post("/b/b", "@image", videoSample(t, "hevc.mp4")), 422).body, "HEVC", "Nejkompatibilnější")
	contains(t, admin.must(admin.post("/b/b", "@image", "\x00\x00\x00\x18ftypheic0000"), 422).body, "nejde nahrát")
	if n() != before {
		t.Error("a refused video left files")
	}
	if m, _ := filepath.Glob(filepath.Join(e.dir, ".kachana-tmp-*")); len(m) != 0 {
		t.Errorf("originals left behind: %v", m)
	}
}

func TestVideoSizeLimit(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.board("b", "10")
	form := []string{"name", "K", "anon_name", "Někdo", "accent", "#ff0000", "theme", "dark", "lang", "cs", "rules", ""}
	admin.must(admin.post("/admin/instance", append(form, "video_mb", "0")...), 422)
	admin.must(admin.post("/admin/instance", append(form, "video_mb", "1")...), 303)
	admin.must(admin.post("/admin/instance", form...), 303)
	contains(t, admin.get("/admin/instance").body, `name="video_mb" value="1"`)

	big := videoSample(t, "h264_aac.mp4") + "\x00\x20\x00\x00free" + string(bytes.Repeat([]byte{0}, 0x200000-8))
	contains(t, admin.must(admin.post("/b/b", "@image", big), 422).body, "Limit je 1 MB")
	admin.must(admin.post("/admin/instance", append(form, "video_mb", "3")...), 303)
	id := admin.thread("b", "@image", big)

	user := admin.member("pepa", store.RoleUser)
	contains(t, user.get("/t/"+id).body, "<video")
	p, err := e.st.Post(context.Background(), atoi(t, id))
	if err != nil || p.File.Duration <= 0 || !p.File.IsVideo() {
		t.Errorf("%+v %v", p.File, err)
	}
}
