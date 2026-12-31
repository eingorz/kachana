package web

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eingorz/kachana/internal/auth"
	"github.com/eingorz/kachana/internal/push"
	"github.com/eingorz/kachana/internal/store"
)

// fakePush is a push service and all the browsers behind it. The browser of a
// person has the endpoint /<name>.
type fakePush struct {
	t    *testing.T
	srv  *httptest.Server
	key  *ecdh.PrivateKey
	auth []byte
	mu   sync.Mutex
	got  map[string][]map[string]string
}

func newFakePush(t *testing.T) *fakePush {
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakePush{t: t, key: key, auth: []byte("0123456789abcdef"), got: map[string][]map[string]string{}}
	f.srv = httptest.NewTLSServer(f)
	t.Cleanup(f.srv.Close)
	return f
}

// decrypt does what a browser does (RFC 8291).
func (f *fakePush) decrypt(body []byte) ([]byte, error) {
	salt, server, sealed := body[:16], body[21:86], body[86:]
	pub, err := ecdh.P256().NewPublicKey(server)
	if err != nil {
		return nil, err
	}
	secret, err := f.key.ECDH(pub)
	if err != nil {
		return nil, err
	}
	ikm, _ := hkdf.Key(sha256.New, secret, f.auth, "WebPush: info\x00"+string(f.key.PublicKey().Bytes())+string(server), 32)
	cek, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, nonce, sealed, nil)
	return bytes.TrimRight(plain, "\x00\x02"), err
}

func (f *fakePush) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	plain, err := f.decrypt(body)
	var m map[string]string
	if err == nil {
		err = json.Unmarshal(plain, &m)
	}
	if err != nil {
		f.t.Errorf("message for %s: %v", r.URL.Path, err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	name := strings.TrimPrefix(r.URL.Path, "/")
	f.got[name] = append(f.got[name], m)
	w.WriteHeader(http.StatusCreated)
}

// enable turns notifications on for the login of c. It goes around the web
// handler, which rightly refuses the port of a local server.
func (f *fakePush) enable(c *client) {
	f.t.Helper()
	u, _ := url.Parse(c.srv.URL)
	for _, k := range c.http.Jar.Cookies(u) {
		err := c.st.Push().Subscribe(context.Background(), auth.HashToken(k.Value),
			push.Subscription{Endpoint: f.srv.URL + "/" + c.name, P256dh: f.key.PublicKey().Bytes(), Auth: f.auth})
		if err != nil {
			f.t.Fatal(err)
		}
	}
}

// take waits until everybody got the expected number of messages, makes sure
// that nothing more comes, and forgets them.
func (f *fakePush) take(want map[string]int) map[string][]map[string]string {
	f.t.Helper()
	counts := func() map[string]int {
		f.mu.Lock()
		defer f.mu.Unlock()
		out := map[string]int{}
		for k, v := range f.got {
			out[k] = len(v)
		}
		return out
	}
	for end := time.Now().Add(5 * time.Second); !maps.Equal(counts(), want) && time.Now().Before(end); {
		time.Sleep(2 * time.Millisecond)
	}
	time.Sleep(60 * time.Millisecond)
	if got := counts(); !maps.Equal(got, want) {
		f.t.Fatalf("notifications %v, want %v", got, want)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.got
	f.got = map[string][]map[string]string{}
	return out
}

func TestNotifications(t *testing.T) {
	t.Parallel()
	fake := newFakePush(t)
	e := newEnvWith(t, fake.srv.Client())
	admin := e.setup()
	admin.board("b", "10")
	alice, bob, carol := admin.member("alice", store.RoleUser), admin.member("bob", store.RoleUser), admin.member("Carol", store.RoleUser)
	for _, c := range []*client{alice, bob, carol} {
		fake.enable(c)
	}

	op := alice.thread("b", "body", "ahoj", "as", "name")
	fake.take(map[string]int{})

	// The author of the thread hears about a reply that quotes nobody.
	r1 := bob.reply(op, "body", "bez citace", "as", "name")
	m := fake.take(map[string]int{"alice": 1})["alice"][0]
	if m["title"] != "Kachana: nová odpověď · /b/" || m["body"] != "bob: bez citace" || m["url"] != "/t/"+op+"#p"+r1 {
		t.Errorf("reply: %v", m)
	}
	alice.reply(op, "body", "sama sobě >>"+op+" @alice")
	fake.take(map[string]int{})
	bob.reply(op, "body", ">>"+op+" @alice ještě jednou")
	fake.take(map[string]int{"alice": 1})
	// Quoted, mentioned and the author of the thread at once.
	r2 := carol.reply(op, "body", ">>"+r1+"\n@Alice @nikdo", "as", "anon")
	got := fake.take(map[string]int{"alice": 1, "bob": 1})
	if b := got["bob"][0]["body"]; b != "Anonymní kachna 1: @Alice @nikdo" {
		t.Errorf("anonymous reply: %q", b)
	}
	bob.thread("b", "body", "@carol pojď sem")
	if m := fake.take(map[string]int{"Carol": 1})["Carol"][0]; !strings.Contains(m["title"], "zmínka") {
		t.Errorf("mention: %v", m)
	}
	page := article(t, bob.get("/t/"+op).body, r2)
	contains(t, page, `<a class="mention" href="/u/alice">@alice</a>`, "@nikdo")
	if strings.Contains(page, "/u/nikdo") {
		t.Error("a mention of nobody is a link")
	}

	// Without a login nothing arrives any more.
	alice.must(alice.post("/logout"), 303)
	bob.reply(op, "body", "slyšíš?")
	fake.take(map[string]int{})
}

func TestNotificationHidesAnonymousAuthor(t *testing.T) {
	t.Parallel()
	var seen []string
	for _, secretive := range []string{"alice", "bob"} {
		fake := newFakePush(t)
		e := newEnvWith(t, fake.srv.Client())
		admin := e.setup()
		admin.board("b", "10")
		people := map[string]*client{"alice": admin.member("alice", store.RoleUser), "bob": admin.member("bob", store.RoleUser)}
		reader := admin.member("divak", store.RoleUser)
		mod := admin.member("moda", store.RoleMod)
		for _, c := range []*client{reader, mod, admin} {
			fake.enable(c)
			c.must(c.post("/push/prefs", "reply", "1", "mention", "1", "thread", "1"), 303)
		}
		author := people[secretive]
		op := reader.thread("b", "body", "thread", "as", "anon")
		author.reply(op, "body", "odpověď", "as", "anon")
		author.reply(op, "body", ">>"+op+" citace", "as", "anon", "@image", picture(10, 10))
		author.reply(op, "body", "@moda @sef zmínka", "as", "anon")
		author.thread("b", "subject", "nový", "body", "tajný thread", "as", "anon")
		got := fake.take(map[string]int{"divak": 4, "moda": 3, "sef": 3})
		// Admins may look the author up on the site; a notification on a locked
		// screen does not say it even to them.
		var all []string
		for name, list := range got {
			for _, m := range list {
				all = append(all, fmt.Sprint(name, " ", m))
			}
		}
		slices.Sort(all)
		s := strings.Join(all, "\n")
		if strings.Contains(s, "alice") || strings.Contains(s, "bob") {
			t.Errorf("author in\n%s", s)
		}
		seen = append(seen, s)
	}
	if seen[0] != seen[1] {
		t.Errorf("notifications depend on the author:\n%s\n--- vs\n%s", seen[0], seen[1])
	}
}

func TestAppFilesAndSubscription(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	guest := e.client()
	for _, p := range []string{"/manifest.webmanifest", "/sw.js", "/offline", "/pwa/push.js", "/pwa/icon-192.png"} {
		guest.must(guest.get(p), 200)
	}
	contains(t, guest.get("/login").body, `rel="manifest"`, `data-user=""`)
	contains(t, admin.get("/settings").body, `id="push"`, `action="/push/prefs"`)
	contains(t, admin.get("/").header.Get("Content-Security-Policy"), "manifest-src 'self'")

	key, _ := ecdh.P256().GenerateKey(rand.Reader)
	b64 := base64.RawURLEncoding.EncodeToString
	sub := []string{"endpoint", "https://push.example/x", "p256dh", b64(key.PublicKey().Bytes()), "auth", b64(make([]byte, 16))}
	admin.must(admin.post("/push/subscribe", sub...), 204)
	guest.must(guest.post("/push/subscribe", sub...), 303)
	sub[1] = "http://127.0.0.1/"
	admin.must(admin.post("/push/subscribe", sub...), 400)
	d, err := e.st.Push().Devices(context.Background(), e.userID("sef"))
	if err != nil || len(d) != 1 {
		t.Errorf("%d devices, %v", len(d), err)
	}
	admin.must(admin.post("/push/unsubscribe", "endpoint", "https://push.example/x"), 204)
	admin.csrf = "spatny"
	admin.must(admin.post("/push/test"), 403)
}
