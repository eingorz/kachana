package web

import (
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/eingorz/kachana/internal/store"
)

func TestThreadNeedsPictureOrVideo(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.board("b", "50")
	admin.must(admin.post("/admin/boards", "slug", "c", "name", "Druhý", "category", "1", "position", "1", "thread_limit", "10"), 303)
	contains(t, admin.get("/new").body, "Thread začíná obrázkem nebo videem", `name="image"`, " required>")

	for _, path := range []string{"/new", "/b/c"} {
		r := admin.must(admin.post(path, "board", "c", "subject", "Můj nadpis", "body", "Můj text", "as", "anon"), 422)
		contains(t, r.body, "musí mít obrázek nebo video", `value="Můj nadpis"`, ">Můj text</textarea>", `value="c" selected`, `value="anon" checked`)
	}
	admin.must(admin.post("/new", "board", "c", "body", "x", "@image", ""), 422) // what a browser sends for no file
	admin.must(admin.post("/new", "board", "c", "body", "x", "@poster", small), 422)
	if all, err := e.st.LiveThreads(t.Context(), 2, -1, 0); err != nil || len(all) != 0 {
		t.Fatal(all, err)
	}
	op := admin.thread("c", "@image", picture(30, 20)) // text is not needed
	admin.thread("c", "body", "video", "@image", videoSample(t, "h264_aac.mp4"))
	contains(t, admin.get("/t/"+op).body, `id="p`+op+`"`)
	if strings.Contains(admin.get("/t/"+op).body, " required>") {
		t.Error("a reply asks for a file")
	}
	admin.reply(op, "body", "bez souboru")

	// Threads from before, and those of an import, work on.
	old, err := e.st.CreateThread(t.Context(), 2, "Starý", store.NewPost{UserID: 1, Body: "bez obrázku"})
	if err != nil {
		t.Fatal(err)
	}
	id := strconv.FormatInt(old, 10)
	admin.reply(id, "body", "jde to")
	for _, p := range []string{"/t/" + id, "/b/c", "/b/c/catalog", "/"} {
		contains(t, admin.must(admin.get(p), 200).body, "bez obrázku")
	}
	admin.must(admin.get("/feed"), 200)
}

func TestPicturesAreWhole(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.board("b", "50")
	size := regexp.MustCompile(`alt="Obrázek [^"]*" width="(\d+)" height="(\d+)"`)
	for _, c := range []struct {
		w, h        int
		first, post string
	}{{200, 150, "200 150", "200 150"}, {900, 800, "900 800", "360 320"}, {3000, 1500, "2560 1280", "360 180"}, {80, 1200, "80 1200", "24 360"}, {1, 1, "1 1", "1 1"}} {
		op := admin.thread("b", "subject", "s", "@image", picture(c.w, c.h))
		re := admin.reply(op, "@image", picture(c.w, c.h))
		page := admin.get("/t/" + op).body
		if m := size.FindStringSubmatch(article(t, page, op)); m == nil || m[1]+" "+m[2] != c.first {
			t.Errorf("%d×%d: the first post has %v", c.w, c.h, m)
		}
		if m := size.FindStringSubmatch(article(t, page, re)); m == nil || m[1]+" "+m[2] != c.post {
			t.Errorf("%d×%d: a reply has %v", c.w, c.h, m)
		}
		_, first, _ := strings.Cut(page, `<article class="first`)
		first, _, _ = strings.Cut(first, "</article>")
		if strings.Contains(first, `src="/file/`) && strings.Contains(first, "?thumb") {
			t.Error("the thread shows a preview instead of the picture")
		}
		if strings.HasPrefix(first, " tall") != (c.h == 1200) {
			t.Errorf("%d×%d: %.20q", c.w, c.h, first)
		}
	}
}
