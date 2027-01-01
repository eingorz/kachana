package push

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eingorz/kachana/internal/push/pushtest"
)

// The cast: every user has the session "s<ID>" and wrote post 100+ID.
const (
	alice = int64(iota + 1)
	bob
	carol
	dave
)

var names = map[int64]string{alice: "alice", bob: "bob", carol: "carol", dave: "dave"}

type delivery struct {
	header http.Header
	msg    message
	raw    []byte // decrypted
}

// world is a service, its database and a fake push service. A browser of a
// user has the endpoint /<user>.
type world struct {
	t       *testing.T
	db      *sql.DB
	store   *SQLStore
	service *Service
	push    *httptest.Server
	log     *lockedBuffer
	auth    []byte
	keys    map[string]*ecdh.PrivateKey // by path

	mu     sync.Mutex
	got    map[string][]delivery
	tries  map[string]int
	answer func(path string, try int) (status int, header map[string]string)
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func newWorld(t *testing.T) *world {
	db, err := pushtest.Open(t.TempDir(), Schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	w := &world{t: t, db: db, store: &SQLStore{DB: db}, log: &lockedBuffer{}, auth: []byte("0123456789abcdef"),
		keys: map[string]*ecdh.PrivateKey{}, got: map[string][]delivery{}, tries: map[string]int{}}
	w.push = httptest.NewTLSServer(http.HandlerFunc(w.receive))
	t.Cleanup(w.push.Close)
	for id, name := range names {
		w.exec("INSERT INTO users (id, name_key) VALUES (?, ?)", id, name)
		w.exec("INSERT INTO sessions (token_hash, user_id, expires_at) VALUES (?, ?, ?)", fmt.Sprint("s", id), id, time.Now().Add(time.Hour).Unix())
		w.exec("INSERT INTO posts (id, user_id) VALUES (?, ?)", 100+id, id)
		w.subscribe(fmt.Sprint("s", id), fmt.Sprint("/", id))
	}
	site, _ := url.Parse("https://duck.example")
	w.service, err = newService(t.Context(), Config{
		Store: w.store, PublicURL: site, Log: log.New(w.log, "", 0),
		Instance: func(context.Context) (Instance, error) {
			return Instance{Name: "Rybník", AnonName: "Anonymní kachna", Lang: "cs", Accent: "#0e9f6e", Theme: "system"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	w.service.baseDelay = time.Millisecond
	// The fake server is local, so only the address check differs from real use.
	w.service.client = newClient(func(ip netip.Addr) bool { return ip.IsLoopback() })
	w.service.client.Transport.(*http.Transport).TLSClientConfig = w.push.Client().Transport.(*http.Transport).TLSClientConfig
	w.service.start()
	t.Cleanup(w.service.Close)
	return w
}

func (w *world) exec(q string, args ...any) {
	w.t.Helper()
	if _, err := w.db.Exec(q, args...); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) subscribe(session, path string) {
	w.t.Helper()
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		w.t.Fatal(err)
	}
	w.mu.Lock()
	w.keys[path] = key
	w.mu.Unlock()
	sub := Subscription{Endpoint: w.push.URL + path, P256dh: key.PublicKey().Bytes(), Auth: w.auth}
	if err := w.store.Subscribe(w.t.Context(), session, sub); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) subscribed(path string) (ok bool) {
	w.t.Helper()
	if err := w.db.QueryRow("SELECT EXISTS (SELECT 1 FROM push_subscriptions WHERE endpoint = ?)", w.push.URL+path).Scan(&ok); err != nil {
		w.t.Fatal(err)
	}
	return ok
}

func (w *world) receive(rw http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	w.mu.Lock()
	defer w.mu.Unlock()
	w.tries[r.URL.Path]++
	status := http.StatusCreated
	if w.answer != nil {
		var h map[string]string
		status, h = w.answer(r.URL.Path, w.tries[r.URL.Path])
		for k, v := range h {
			rw.Header().Set(k, v)
		}
	}
	if status == http.StatusCreated {
		key := w.keys[r.URL.Path]
		if err != nil || key == nil || r.Method != http.MethodPost {
			w.t.Errorf("unexpected %s %s: %v", r.Method, r.URL.Path, err)
			return
		}
		d := delivery{header: r.Header.Clone()}
		if d.raw, err = decrypt(key, w.auth, body); err != nil {
			w.t.Errorf("decrypt: %v", err)
		}
		if err := json.Unmarshal(d.raw, &d.msg); err != nil {
			w.t.Errorf("payload: %v", err)
		}
		w.got[r.URL.Path] = append(w.got[r.URL.Path], d)
	}
	rw.WriteHeader(status)
}

func (w *world) deliveries(path string) []delivery {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]delivery(nil), w.got[path]...)
}

func (w *world) attempts(path string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.tries[path]
}

func (w *world) wait(what string, ok func() bool) {
	w.t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			w.t.Fatalf("timeout: %s; log: %s", what, w.log)
		}
	}
}

// idle tells that nothing is queued or being sent.
func (s *Service) idle() bool {
	s.queueMu.Lock()
	defer s.queueMu.Unlock()
	return len(s.queues) == 0
}

// settle waits until nothing is queued, sent or waiting for a retry.
func (w *world) settle() {
	w.t.Helper()
	w.service.Notify(Event{PostID: 999, ThreadID: 1, Quoted: []int64{100 + dave}, AuthorID: alice, AuthorName: "alice", Body: "marker"})
	w.wait("marker", func() bool {
		for _, d := range w.deliveries(fmt.Sprint("/", dave)) {
			if d.msg.Tag == "p999" {
				return w.service.waiting.Load() == 0 && w.service.idle()
			}
		}
		return false
	})
	time.Sleep(20 * time.Millisecond)
}

func replyTo(user int64) Event {
	return Event{PostID: 500, ThreadID: 101, Board: "b", Body: ">>" + fmt.Sprint(100+user) + "\nkvák kvák",
		Quoted: []int64{100 + user}, AuthorID: bob, AuthorName: "bob"}
}

func TestDelivery(t *testing.T) {
	w := newWorld(t)
	w.service.Notify(replyTo(alice))
	w.wait("delivery", func() bool { return len(w.deliveries("/1")) == 1 })
	d := w.deliveries("/1")[0]
	want := message{Title: "Rybník: nová odpověď · /b/", Body: "bob: kvák kvák", URL: "/t/101#p500", Tag: "p500",
		Icon: assetURL("icon-192.png"), Badge: assetURL("badge-96.png")}
	if d.msg != want {
		t.Errorf("got  %+v\nwant %+v", d.msg, want)
	}
	for k, v := range map[string]string{"Ttl": "86400", "Content-Encoding": "aes128gcm", "Content-Type": "application/octet-stream", "Urgency": "high"} {
		if d.header.Get(k) != v {
			t.Errorf("%s = %q, want %q", k, d.header.Get(k), v)
		}
	}
	if c := checkVAPID(t, d.header.Get("Authorization"), w.push.URL, w.service.vapid.public, time.Now()); c["sub"] != "https://duck.example" {
		t.Errorf("sub = %v", c["sub"])
	}
}

func TestRetry(t *testing.T) {
	w := newWorld(t)
	w.answer = func(path string, try int) (int, map[string]string) {
		switch {
		case path == "/1" && try == 1:
			return http.StatusServiceUnavailable, nil
		case path == "/1" && try == 2:
			return http.StatusTooManyRequests, map[string]string{"Retry-After": "1"}
		}
		return http.StatusCreated, nil
	}
	start := time.Now()
	w.service.Notify(replyTo(alice))
	w.wait("delivery after retries", func() bool { return len(w.deliveries("/1")) == 1 })
	if n := w.attempts("/1"); n != 3 {
		t.Errorf("%d attempts, want 3", n)
	}
	if d := time.Since(start); d < time.Second {
		t.Errorf("Retry-After ignored, delivered after %s", d)
	}
	w.settle()
	if n := w.attempts("/1"); n != 3 {
		t.Errorf("delivered again: %d attempts", n)
	}
}

func TestRetryGivesUp(t *testing.T) {
	w := newWorld(t)
	w.answer = func(path string, _ int) (int, map[string]string) {
		if path == "/1" {
			return http.StatusInternalServerError, nil
		}
		return http.StatusCreated, nil
	}
	w.service.Notify(replyTo(alice))
	w.wait("giving up", func() bool { return strings.Contains(w.log.String(), "giving up") })
	w.settle()
	if n := w.attempts("/1"); n != maxAttempts {
		t.Errorf("%d attempts, want %d", n, maxAttempts)
	}
	if !w.subscribed("/1") {
		t.Error("a broken push service must not cost the subscription")
	}
	if strings.Contains(w.log.String(), w.push.URL+"/1") {
		t.Error("endpoint in the log")
	}
}

func TestDeadSubscriptionIsDeleted(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusGone} {
		w := newWorld(t)
		w.answer = func(path string, _ int) (int, map[string]string) {
			if path == "/1" {
				return status, nil
			}
			return http.StatusCreated, nil
		}
		w.service.Notify(replyTo(alice))
		w.wait("deletion", func() bool { return !w.subscribed("/1") })
		w.service.Notify(replyTo(alice))
		w.settle()
		if n := w.attempts("/1"); n != 1 {
			t.Errorf("%d: %d attempts, want 1", status, n)
		}
		if !w.subscribed("/2") {
			t.Error("another subscription deleted")
		}
	}
}

func TestRefusalAndRedirect(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusForbidden, http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		w := newWorld(t)
		w.answer = func(path string, _ int) (int, map[string]string) {
			if path == "/1" {
				return status, map[string]string{"Location": w.push.URL + "/2"}
			}
			return http.StatusCreated, nil
		}
		w.service.Notify(replyTo(alice))
		w.wait("refusal", func() bool { return strings.Contains(w.log.String(), fmt.Sprint("status ", status)) })
		w.settle()
		if a, b := w.attempts("/1"), w.attempts("/2"); a != 1 || b != 0 {
			t.Errorf("%d: %d attempts, %d at the redirect target", status, a, b)
		}
		if !w.subscribed("/1") {
			t.Errorf("%d: subscription deleted", status)
		}
	}
}

// With the real address check nothing reaches the local server.
func TestLocalEndpointIsNotContacted(t *testing.T) {
	w := newWorld(t)
	w.service.client.Transport = newClient(publicAddr).Transport
	w.service.Notify(replyTo(alice))
	w.wait("block", func() bool { return strings.Contains(w.log.String(), errBlocked.Error()) })
	if w.attempts("/1") != 0 {
		t.Error("request got through")
	}
}

func TestLogoutStopsDelivery(t *testing.T) {
	for name, end := range map[string]string{
		"logout":  "DELETE FROM sessions WHERE user_id = 1",
		"expired": "UPDATE sessions SET expires_at = 1 WHERE user_id = 1",
		"ban":     "UPDATE users SET banned = 1 WHERE id = 1",
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.answer = func(path string, _ int) (int, map[string]string) {
				if path == "/1" {
					w.exec(end) // between the first attempt and the retry
					return http.StatusServiceUnavailable, nil
				}
				return http.StatusCreated, nil
			}
			w.service.Notify(replyTo(alice))
			w.wait("first attempt", func() bool { return w.attempts("/1") == 1 })
			w.service.Notify(replyTo(alice))
			w.settle()
			if n := w.attempts("/1"); n != 1 {
				t.Errorf("%d attempts, want 1", n)
			}
			if name == "logout" && w.subscribed("/1") {
				t.Error("subscription outlived the session")
			}
		})
	}
}

func TestRecipients(t *testing.T) {
	w := newWorld(t)
	ctx := t.Context()
	set := func(u int64, p Prefs) {
		if err := w.store.SetPrefs(ctx, u, p); err != nil {
			t.Fatal(err)
		}
	}
	set(carol, Prefs{Replies: true, Mentions: true, Threads: true})
	w.exec("INSERT INTO posts (id, user_id, deleted) VALUES (200, 4, 1), (201, NULL, 0)")
	check := func(name string, e Event, want map[int64]Kind) {
		t.Helper()
		got, err := w.service.recipients(ctx, e)
		if err != nil || !maps.Equal(got, want) {
			t.Errorf("%s: got %v, want %v (%v)", name, got, want, err)
		}
	}
	check("reply", Event{PostID: 9, ThreadID: 1, AuthorID: bob, Quoted: []int64{101, 101, 9999}}, map[int64]Kind{alice: Reply})
	check("own post", Event{PostID: 9, ThreadID: 1, AuthorID: bob, Quoted: []int64{102}, Body: "@bob"}, map[int64]Kind{})
	check("deleted and unknown author", Event{PostID: 9, ThreadID: 1, AuthorID: bob, Quoted: []int64{200, 201}}, map[int64]Kind{})
	check("mention", Event{PostID: 9, ThreadID: 1, AuthorID: bob, Body: "ahoj @Alice, @nobody"}, map[int64]Kind{alice: Mention})
	check("both", Event{PostID: 9, ThreadID: 1, AuthorID: bob, Quoted: []int64{101}, Body: "@alice"}, map[int64]Kind{alice: Reply})
	check("thread", Event{PostID: 9, ThreadID: 9, AuthorID: bob, Body: "@alice"}, map[int64]Kind{alice: Mention, carol: Thread})
	check("thread by its follower", Event{PostID: 9, ThreadID: 9, AuthorID: carol}, map[int64]Kind{})
	check("reply is not a thread", Event{PostID: 9, ThreadID: 1, AuthorID: bob}, map[int64]Kind{})
	set(alice, Prefs{Mentions: true})
	check("replies off", Event{PostID: 9, ThreadID: 1, AuthorID: bob, Quoted: []int64{101}}, map[int64]Kind{})
	check("replies off, mentioned", Event{PostID: 9, ThreadID: 1, AuthorID: bob, Quoted: []int64{101}, Body: "@alice"}, map[int64]Kind{alice: Mention})
	set(alice, Prefs{})
	check("all off", Event{PostID: 9, ThreadID: 1, AuthorID: bob, Quoted: []int64{101}, Body: "@alice"}, map[int64]Kind{})
}

// Two people post the same thing anonymously. What reaches the recipient, in
// the message and around it, must be identical.
func TestAnonymousAuthorDoesNotLeak(t *testing.T) {
	// Values that cannot appear by chance.
	authors := []struct {
		id   int64
		name string
	}{{7070701, "Tajnykacer"}, {8080802, "Skrytahusa"}}
	for _, kind := range []Kind{Reply, Mention, Thread} {
		var seen []delivery
		for _, a := range authors {
			w := newWorld(t)
			w.exec("INSERT INTO users (id, name_key) VALUES (?, ?)", a.id, strings.ToLower(a.name))
			e := Event{PostID: 500, ThreadID: 101, Board: "b", Subject: "předmět", Body: "kvák", HasFile: true,
				AuthorID: a.id, AuthorName: a.name, AnonNumber: 3}
			switch kind {
			case Reply:
				e.Quoted = []int64{100 + alice}
			case Mention:
				e.Body = "kvák @alice"
			case Thread:
				e.PostID = e.ThreadID
				if err := w.store.SetPrefs(t.Context(), alice, Prefs{Threads: true}); err != nil {
					t.Fatal(err)
				}
			}
			w.service.Notify(e)
			w.wait("delivery", func() bool { return len(w.deliveries("/1")) == 1 })
			d := w.deliveries("/1")[0]
			claims := checkVAPID(t, d.header.Get("Authorization"), w.push.URL, w.service.vapid.public, time.Now())
			d.header.Del("Authorization") // each world has its own key
			seen = append(seen, d)
			for _, s := range []string{string(d.raw), fmt.Sprint(d.header), fmt.Sprint(claims), w.log.String()} {
				if low := strings.ToLower(s); strings.Contains(low, strings.ToLower(a.name)) || strings.Contains(low, fmt.Sprint(a.id)) {
					t.Errorf("%s: author found in %s", kind, s)
				}
			}
			if !strings.Contains(d.msg.Body, "Anonymní kachna 3") {
				t.Errorf("%s: body %q", kind, d.msg.Body)
			}
		}
		if !bytes.Equal(seen[0].raw, seen[1].raw) {
			t.Errorf("%s: messages differ:\n%s\n%s", kind, seen[0].raw, seen[1].raw)
		}
		if fmt.Sprint(seen[0].header) != fmt.Sprint(seen[1].header) {
			t.Errorf("%s: headers differ:\n%s\n%s", kind, seen[0].header, seen[1].header)
		}
	}
}

func TestMessageFitsAndSpeaksBothLanguages(t *testing.T) {
	long := strings.Repeat("🦆\"<", 10000)
	in := Instance{Name: strings.Repeat("ř", 60), AnonName: "x"}
	for _, lang := range []string{"cs", "en"} {
		for _, k := range []Kind{Reply, Mention, Thread, test} {
			b, err := newMessage(Event{PostID: 1 << 62, ThreadID: 1 << 62, Board: "board", Subject: long, Body: long, AuthorName: "alice"}, k, in, lang).encode()
			if err != nil || len(b) > maxPlain {
				t.Errorf("%s %s: %d bytes, %v", lang, k, len(b), err)
			}
		}
	}
	m := newMessage(Event{PostID: 2, ThreadID: 1, Body: ">>1", HasFile: true, AuthorName: "alice"}, Reply, Instance{Name: "Pond"}, "en")
	if m.Title != "Pond: new reply" || m.Body != "alice: (attachment)" {
		t.Errorf("%+v", m)
	}
	for k := range texts["cs"] {
		if texts["en"][k] == "" {
			t.Errorf("missing English text %s", k)
		}
	}
	if len(texts["cs"]) != len(texts["en"]) {
		t.Error("languages have different texts")
	}
}

func TestMentions(t *testing.T) {
	for in, want := range map[string]string{
		"@Pepa ahoj":                    "pepa",
		"čau @řízek.":                   "řízek. řízek",
		"(@jan_1) @ab,@cd @ab":          "jan_1 ab cd",
		"mail@example.com":              "",
		"https://example.com/@pepa":     "",
		"@ @x @@ab":                     "",
		strings.Repeat("@pepa ", 10000): "pepa",
	} {
		if got := strings.Join(Mentions(in), " "); got != want {
			t.Errorf("%.40q: got %q, want %q", in, got, want)
		}
	}
}

func TestVAPIDKeySurvivesRestart(t *testing.T) {
	w := newWorld(t)
	again, err := New(t.Context(), w.service.Config)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if again.vapid.public != w.service.vapid.public {
		t.Error("the key changed")
	}
}

func TestSubscribeReplaces(t *testing.T) {
	w := newWorld(t)
	w.subscribe("s1", "/new")
	if w.subscribed("/1") || !w.subscribed("/new") {
		t.Error("the old subscription of the session stayed")
	}
	// The same browser, now used by somebody else.
	w.subscribe("s2", "/new")
	if d, err := w.store.Devices(t.Context(), alice); err != nil || len(d) != 0 {
		t.Errorf("alice still has %d devices, %v", len(d), err)
	}
	if err := w.store.Subscribe(t.Context(), "unknown", Subscription{Endpoint: "https://push.example/"}); err == nil {
		t.Error("subscription without a session")
	}
}

func TestNotifyNeverBlocks(t *testing.T) {
	w := newWorld(t)
	w.service.Close()
	done := make(chan struct{})
	go func() {
		for range eventQueue * 2 {
			w.service.Notify(Event{PostID: 1, ThreadID: 1})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("blocked")
	}
}

func TestConcurrencyIsLimited(t *testing.T) {
	w := newWorld(t)
	var mu sync.Mutex
	now, most := 0, 0
	slow := httptest.NewTLSServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		now++
		most = max(most, now)
		mu.Unlock()
		time.Sleep(5 * time.Millisecond)
		mu.Lock()
		now--
		w.mu.Lock()
		w.tries["slow"]++
		w.mu.Unlock()
		mu.Unlock()
		rw.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(slow.Close)
	key, _ := ecdh.P256().GenerateKey(rand.Reader)
	if err := w.store.Subscribe(t.Context(), "s1", Subscription{Endpoint: slow.URL, P256dh: key.PublicKey().Bytes(), Auth: w.auth}); err != nil {
		t.Fatal(err)
	}
	const total = 60
	for range total {
		w.service.Notify(replyTo(alice))
	}
	w.wait("all deliveries", func() bool { return w.attempts("slow") == total })
	mu.Lock()
	defer mu.Unlock()
	if most > workers {
		t.Errorf("%d requests at once, limit %d", most, workers)
	}
}

// A person whose devices never answer must not delay the others.
func TestSilentDevicesDelayNobodyElse(t *testing.T) {
	w := newWorld(t)
	var mu sync.Mutex
	now, most := 0, 0
	end := make(chan struct{})
	silent := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		mu.Lock()
		now++
		most = max(most, now)
		mu.Unlock()
		io.Copy(io.Discard, r.Body)
		select {
		case <-end:
		case <-r.Context().Done():
		}
		mu.Lock()
		now--
		mu.Unlock()
	}))
	t.Cleanup(silent.Close)
	t.Cleanup(func() { close(end) })
	for i := range maxDevices {
		session := fmt.Sprint("many", i)
		w.exec("INSERT INTO sessions (token_hash, user_id, expires_at) SELECT ?, user_id, expires_at FROM sessions WHERE token_hash = 's1'", session)
		key, _ := ecdh.P256().GenerateKey(rand.Reader)
		if err := w.store.Subscribe(t.Context(), session, Subscription{Endpoint: fmt.Sprint(silent.URL, "/", i), P256dh: key.PublicKey().Bytes(), Auth: w.auth}); err != nil {
			t.Fatal(err)
		}
	}
	w.service.Test(alice)
	w.wait("a silent device", func() bool { mu.Lock(); defer mu.Unlock(); return now > 0 })
	start := time.Now()
	w.service.Notify(Event{PostID: 999, ThreadID: 1, Quoted: []int64{100 + dave}, AuthorID: bob, AuthorName: "bob", Body: "x"})
	w.wait("the other person", func() bool { return len(w.deliveries(fmt.Sprint("/", dave))) > 0 })
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("waited %s", d)
	}
	mu.Lock()
	defer mu.Unlock()
	if most != 1 {
		t.Errorf("%d requests at once for one person", most)
	}
	if sendTimeout > 10*time.Second {
		t.Error("a silent service holds a slot for too long")
	}
}

func TestRetryAfter(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	for in, want := range map[string]time.Duration{
		"": 0, "x": 0, "-5": 0, "120": 2 * time.Minute, "999999999": maxDelay,
		"Fri, 01 Jan 2027 12:00:30 GMT": 30 * time.Second, "Fri, 01 Jan 2027 11:00:00 GMT": 0,
	} {
		if got := retryAfter(in, now); got != want {
			t.Errorf("%q: got %s, want %s", in, got, want)
		}
	}
}
