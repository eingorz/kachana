package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eingorz/kachana/internal/store"
)

func TestTwoUploadsAtOnce(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.board("b", "10")
	a, b := admin.member("alice", store.RoleUser), admin.member("bob", store.RoleUser)
	op := admin.thread("b", "body", "x")
	one, two := *a, *a
	first := one.late("/b/b", "body", "x", "@image", picture(20, 20))
	second := two.late("/settings", "accent_default", "1", "@avatar", picture(20, 20))
	a.must(a.post("/b/b", "body", "třetí", "@image", picture(20, 20)), 429)
	a.must(a.post("/t/"+op, "body", "text projde"), 303)
	b.must(b.post("/b/b", "body", "jiný člověk", "@image", picture(20, 20)), 303)
	a.must(first(), 303)
	a.must(a.post("/b/b", "body", "třetí", "@image", picture(20, 20)), 303)
	a.must(second(), 303)
	// Also a refused upload gives its place back.
	for range 5 {
		a.must(a.post("/b/b", "@image", "nesmysl"), 422)
	}
	if n := len(e.app.uploads.n); n != 0 {
		t.Errorf("%d people still upload", n)
	}
}

func TestFilesOnlyWhereExpected(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.board("b", "10")
	op := admin.thread("b", "body", "x")
	pic := picture(20, 20)
	for _, c := range [][]string{
		{"/settings", "f", "accent_default", "1"}, {"/settings/password", "avatar"}, {"/p/" + op + "/react", "image", "add", "1"},
		{"/b/b", "avatar", "body", "x"}, {"/admin/instance/css", "image", "css", "a{}"}, {"/admin/boards", "image"}, {"/logout", "image"},
	} {
		admin.must(admin.post(c[0], append(c[2:], "@"+c[1], pic)...), 400)
	}
	guest := e.client()
	guest.must(guest.post("/login", "name", "sef", "password", pw, "@image", pic), 400)
	// More than the address can ever use is refused, not stored.
	big := strings.Repeat("x", 45<<20)
	admin.must(admin.post("/settings", "accent_default", "1", "@avatar", big), 413)
	admin.must(admin.post("/b/b", "body", "x", "@poster", big), 413)
}

func TestFullDisk(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.board("b", "10")
	files := func() int {
		m, _ := filepath.Glob(filepath.Join(e.dir, "uploads", "*", "*"))
		return len(m)
	}
	clip, err := os.ReadFile("../video/testdata/h264_aac_keys.mp4")
	if err != nil {
		t.Fatal(err)
	}
	op := admin.thread("b", "body", "x")
	free := int64(200<<20 + 100)
	e.st.Free = func() (int64, error) { return free, nil }
	before := files()
	r := admin.must(admin.post("/b/b", "body", "x", "@image", picture(20, 20)), 507)
	contains(t, r.body, "dochází místo")
	admin.must(admin.post("/settings", "accent_default", "1", "@avatar", picture(20, 20)), 507)
	admin.reply(op, "body", "text projde")

	// There is room for the upload, but not for the cleaned copy of it.
	looks := 0
	e.st.Free = func() (int64, error) {
		if looks++; looks == 1 {
			return 1 << 40, nil
		}
		return 0, nil
	}
	admin.must(admin.post("/b/b", "body", "x", "@image", string(clip)), 507)
	e.st.Free = func() (int64, error) { return 0, os.ErrPermission } // not known

	// Writing fails in the middle: neither a post nor a file may stay.
	up := filepath.Join(e.dir, "uploads")
	if os.Geteuid() != 0 {
		dirs, _ := os.ReadDir(up)
		for _, d := range dirs {
			os.Chmod(filepath.Join(up, d.Name()), 0o500)
		}
		os.Chmod(up, 0o500)
		admin.must(admin.post("/b/b", "body", "x", "@image", string(clip)), 500)
		os.Chmod(up, 0o700)
		for _, d := range dirs {
			os.Chmod(filepath.Join(up, d.Name()), 0o700)
		}
	}
	all, _ := e.st.LiveThreads(t.Context(), 1, -1, 0)
	if len(all) != 1 || files() != before {
		t.Errorf("%d threads, %d files instead of %d", len(all), files(), before)
	}
	admin.must(admin.post("/b/b", "body", "x", "@image", string(clip)), 303)
}
