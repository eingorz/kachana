package web

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/eingorz/kachana/internal/feed"
	"github.com/eingorz/kachana/internal/store"
)

var feedPostRe = regexp.MustCompile(`<article class="feed-post[^"]*" data-post="(\d+)"`)

type feedReader struct {
	*client
	next string
}

func (f *feedReader) page() (ids []string, html string) {
	f.t.Helper()
	var p struct{ HTML, Next string }
	path := "/feed/more"
	if f.next != "" {
		path += "?cursor=" + f.next
	}
	if err := json.Unmarshal([]byte(f.must(f.get(path), 200).body), &p); err != nil {
		f.t.Fatal(err)
	}
	f.next = p.Next
	for _, m := range feedPostRe.FindAllStringSubmatch(p.HTML, -1) {
		ids = append(ids, m[1])
	}
	return ids, p.HTML
}

func TestFeedGoesOnWithoutEarlyRepeats(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	contains(t, admin.must(admin.get("/feed"), 200).body, "Zatím tu nejsou žádné posty")
	admin.board("b", "3")
	user := admin.member("pepa", store.RoleUser)
	const n = 12
	threads := map[string]bool{}
	for i := range n { // most of the threads end up in the archive
		e.setClock(e.clock.Add(1e9 * 60))
		id := admin.thread("b", "subject", fmt.Sprint("t", i), "body", "x")
		threads[id] = true
		for range 4 {
			admin.reply(id, "body", "ODPOVED", "@image", picture(20, 20))
		}
	}
	contains(t, user.must(user.get("/feed"), 200).body, "feed-post", `rel="next"`)

	f := &feedReader{client: user}
	var shown []string
	for len(shown) < 3*n {
		ids, html := f.page()
		if len(ids) == 0 {
			t.Fatal("the feed ended")
		}
		if strings.Contains(html, "ODPOVED") || strings.Contains(html, `width="20"`) {
			t.Fatal("a reply is in the feed")
		}
		for _, id := range ids {
			if !threads[id] {
				t.Fatalf("post %s does not open a thread", id)
			}
		}
		contains(t, html, "4 odpovědi")
		if strings.Contains(html, ` id="p`) {
			t.Error("a repeated post would have a repeated id")
		}
		shown = append(shown, ids...)
	}
	for pass := range 3 {
		part := slices.Clone(shown[pass*n : (pass+1)*n])
		slices.Sort(part)
		if len(slices.Compact(part)) != n {
			t.Errorf("pass %d repeats a post before showing all of them", pass)
		}
	}

	if page := user.get("/feed").body; strings.Contains(page, "ODPOVED") {
		t.Error("a reply is in the feed")
	}

	// Loading a page is not seeing it.
	if a, _ := (&feedReader{client: user}).page(); len(a) == 0 {
		t.Fatal("empty")
	}
	v, err := e.st.Feed().Open(context.Background(), e.userID("pepa"))
	if err != nil || v.Seen != 0 {
		t.Fatalf("loading marked posts as seen: %+v %v", v, err)
	}
	half := shown[:n/2]
	user.must(user.post("/feed/seen", "posts", strings.Join(half, ",")), 204)
	f = &feedReader{client: user}
	var again []string
	for len(again) < n/2 {
		ids, _ := f.page()
		again = append(again, ids...)
	}
	for _, id := range again[:n/2] {
		if slices.Contains(half, id) {
			t.Errorf("post %s was seen but comes before unseen ones", id)
		}
	}
	for _, bad := range []string{"", "x", "1,,2", "-1", strings.Repeat("1,", feed.MaxMark) + "1"} {
		user.must(user.post("/feed/seen", "posts", bad), 400)
	}
	guest := e.client()
	for _, p := range []string{"/feed", "/feed/more", "/p/1/reply"} {
		guest.must(guest.get(p), 303)
	}
	guest.must(guest.post("/feed/seen", "posts", "1"), 303)
}

// The cursor holds a counter of what everyone has seen. It must not be
// readable, or usable by somebody else.
func TestFeedCursorIsOpaque(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.board("b", "10")
	user := admin.member("pepa", store.RoleUser)
	for range 9 {
		admin.thread("b", "body", "x")
	}
	f := &feedReader{client: user}
	f.page()
	raw, err := base64.RawURLEncoding.DecodeString(f.next)
	if err != nil {
		t.Fatal(err)
	}
	_, err = feed.Get(context.Background(), e.st.Feed(), 1, f.next, 1, 1)
	_, err2 := feed.Get(context.Background(), e.st.Feed(), 1, string(raw), 1, 1)
	if err == nil || err2 == nil {
		t.Error("the cursor is readable")
	}
	size := len(f.next)
	admin.must(admin.post("/feed/seen", "posts", "1,2,3,4,5,6,7,8,9"), 204)
	g := &feedReader{client: user}
	if g.page(); len(g.next) != size {
		t.Error("the length of the cursor tells what others have seen")
	}
	admin.must(admin.get("/feed/more?cursor="+f.next), 410)
	admin.must(admin.get("/feed?cursor="+f.next), 303)
	user.must(user.get("/feed/more?cursor="+f.next[1:]), 410)
	user.must(user.get("/feed?cursor="+f.next), 200)
}

// Records about replies from before, when they were in the feed, stay and do no
// harm. A thread whose first post is gone has nothing to show.
func TestFeedWithOneThread(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.board("b", "10")
	id := admin.thread("b", "body", "jediný")
	reply := admin.reply(id, "body", "ODPOVED")
	admin.must(admin.post("/feed/seen", "posts", reply), 204)
	f := &feedReader{client: admin}
	for range 5 {
		if ids, _ := f.page(); !slices.Equal(ids, []string{id}) {
			t.Fatalf("%v instead of %s", ids, id)
		}
	}
	admin.must(admin.post("/feed/seen", "posts", id), 204)
	if ids, _ := f.page(); !slices.Equal(ids, []string{id}) {
		t.Fatalf("after seeing it: %v", ids)
	}
	admin.must(admin.post("/p/"+id+"/delete"), 303)
	if ids, _ := f.page(); len(ids) != 0 {
		t.Errorf("%v", ids)
	}
	contains(t, admin.must(admin.get("/feed"), 200).body, "Zatím tu nejsou žádné posty")
}

func TestFeedReplyAndVideo(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.board("b", "10")
	id := admin.thread("b", "subject", "Klip", "@image", videoSample(t, "vp9_opus.webm"))
	page := admin.get("/feed").body
	contains(t, page, "<video", " muted ", `preload="none"`, "Klip", `href="/p/`+id+`/reply"`, `action="/p/`+id+`/react"`)
	contains(t, page, ">Zapnout zvuk<", `data-unmute="Zapnout zvuk"`)
	if strings.Contains(page, "autoplay") {
		t.Error("only the script may start the current video")
	}
	contains(t, admin.must(admin.get("/p/"+id+"/reply"), 200).body, `action="/t/`+id+`"`, "&gt;&gt;"+id)
	admin.must(admin.post("/t/"+id+"/lock", "locked", "1"), 303)
	admin.must(admin.get("/p/"+id+"/reply"), 403)
	if strings.Contains(admin.get("/feed").body, "/p/"+id+"/reply") {
		t.Error("a locked thread offers a reply")
	}
}

func TestFeedSchemaIsTheMigration(t *testing.T) {
	read := func(p string) string {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return regexp.MustCompile(`(?m)^--.*\n`).ReplaceAllString(string(b), "")
	}
	if read("../feed/schema.sql") != read("../store/migrations/007_feed.sql") {
		t.Error("internal/feed/schema.sql differs from the migration")
	}
}
