package web

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/eingorz/kachana/internal/media"
	"github.com/eingorz/kachana/internal/store"
)

// uploading is how many uploads the server counts right now.
func (e *env) uploading() (n int) {
	e.app.uploads.mu.Lock()
	defer e.app.uploads.mu.Unlock()
	for _, k := range e.app.uploads.n {
		n += k
	}
	return n
}

// late sends a form whose last bytes wait for finish. When late returns, the
// server has already checked who is asking: it reads the body only then. A file
// is also counted as an upload by then. That the client has sent it is not
// enough, on a slow machine the server may not have got to it yet.
func (c *client) late(path string, kv ...string) (finish func() response) {
	c.t.Helper()
	var buf bytes.Buffer
	before, file := c.uploading(), false
	mw := multipart.NewWriter(&buf)
	mw.WriteField("csrf", c.csrf)
	for i := 0; i < len(kv); i += 2 {
		if f, ok := strings.CutPrefix(kv[i], "@"); ok {
			file = true
			w, _ := mw.CreateFormFile(f, "x")
			io.WriteString(w, kv[i+1])
		} else {
			mw.WriteField(kv[i], kv[i+1])
		}
	}
	mw.Close()
	pr, pw := io.Pipe()
	req, _ := http.NewRequest("POST", c.srv.URL+path, pr)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Expect", "100-continue")
	h := *c.http
	h.Transport = &http.Transport{ExpectContinueTimeout: time.Minute}
	type result struct {
		r   *http.Response
		err error
	}
	done := make(chan result, 1)
	go func() { r, err := h.Do(req); done <- result{r, err} }()
	all := buf.Bytes()
	started := make(chan error, 1)
	go func() { _, err := pw.Write(all[:len(all)-10]); started <- err }()
	select {
	case err := <-started:
		if err != nil {
			c.t.Fatal(err)
		}
	case res := <-done:
		c.t.Fatalf("answered before the end: %+v", res)
	}
	for wait := time.Now().Add(time.Minute); file && c.uploading() == before; time.Sleep(time.Millisecond) {
		select {
		case res := <-done:
			c.t.Fatalf("answered before the end: %+v", res)
		default:
		}
		if time.Now().After(wait) {
			c.t.Fatal("the server does not count the upload")
		}
	}
	return func() response {
		c.t.Helper()
		pw.Write(all[len(all)-10:])
		pw.Close()
		res := <-done
		if res.err != nil {
			c.t.Fatal(res.err)
		}
		defer res.r.Body.Close()
		b, _ := io.ReadAll(res.r.Body)
		return response{res.r.StatusCode, string(b), res.r.Header.Get("Location"), res.r.Header}
	}
}

func TestBanCountsForUnfinishedRequests(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.board("b", "10")
	clip, err := os.ReadFile("../video/testdata/h264_aac_keys.mp4")
	if err != nil {
		t.Fatal(err)
	}
	op := admin.thread("b", "body", "thread")
	bad := admin.member("zly", store.RoleUser)
	second := admin.member("druhy", store.RoleAdmin)
	var ends []func() response
	for _, f := range [][]string{
		{"/b/b", "body", "pozdě"}, {"/new", "board", "b", "body", "pozdě"},
		{"/t/" + op, "body", "pozdě", "@image", string(clip)}, {"/settings", "bio", "pozdě", "accent_default", "1", "@avatar", picture(20, 20)},
		{"/p/" + op + "/react", "add", "1"},
	} {
		c := *bad // a device each
		ends = append(ends, c.late(f[0], f[1:]...))
	}
	role := fmt.Sprintf("/admin/users/%d/role", e.userID("druhy"))
	promote := second.late(role, "role", "admin")
	invite := second.late("/mod/invites", "uses", "0", "days", "0")
	logo := second.late("/admin/instance/logo", "use", "colour", "@image", picture(20, 20))

	admin.must(admin.post(fmt.Sprintf("/mod/users/%d/ban", e.userID("zly")), "days", "0"), 303)
	admin.must(admin.post(role, "role", "user"), 303)
	for i, end := range ends {
		if r := end(); r.code != 303 || r.location != "/login" {
			t.Errorf("request %d: %d %q", i, r.code, r.location)
		}
	}
	for _, end := range []func() response{promote, invite, logo} {
		admin.must(end(), 403)
	}
	ctx := t.Context()
	u, _ := e.st.UserByName(ctx, "druhy")
	z, _ := e.st.UserByName(ctx, "zly")
	th, _ := e.st.Thread(ctx, 1)
	st, _ := e.st.Settings(ctx)
	if u.Role != store.RoleUser || z.Bio != "" || z.AvatarKey != "" || th.Replies != 0 || st.Brand.Logo.Set() {
		t.Errorf("%+v %+v %+v %+v", u, z, th, st.Brand)
	}
	if all, _ := e.st.LiveThreads(ctx, 1, -1, 0); len(all) != 1 {
		t.Errorf("%d threads", len(all))
	}
}

// An image can wait for its turn after the whole body is here.
func TestBanCountsWhileAnImageWaits(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	m := admin.member("pepa", store.RoleUser)
	r := httptest.NewRequest("POST", "/settings", nil)
	for _, c := range m.http.Jar.Cookies(func() *url.URL { u, _ := url.Parse(e.srv.URL); return u }()) {
		r.AddCookie(c)
	}
	q := &request{Request: r, s: e.app, level: member}
	if err := q.authenticate(); err != nil || q.user == nil {
		t.Fatal(err, q.user)
	}
	if _, err := processed(q, nil, func(media.Source) (int, error) { return 1, nil }); err != nil {
		t.Error(err)
	}
	if _, err := processed(q, nil, func(media.Source) (int, error) {
		_, err := e.st.Ban(t.Context(), q.user.ID, time.Time{}, "")
		return 1, err
	}); !errors.Is(err, errLoggedOut) {
		t.Error(err)
	}
}

// A failed test must end although a request it has started never will.
func TestFailureDoesNotHang(t *testing.T) {
	if os.Getenv("KACHANA_FAIL") != "" {
		e := newEnv(t)
		admin := e.setup()
		admin.board("b", "10")
		admin.late("/b/b", "body", "x", "@image", small)
		t.Fatal("on purpose")
	}
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestFailureDoesNotHang$")
	cmd.Env = append(os.Environ(), "KACHANA_FAIL=1")
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil || err == nil || !strings.Contains(string(out), "on purpose") {
		t.Errorf("%v\n%s", err, out)
	}
}
