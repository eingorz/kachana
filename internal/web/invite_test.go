package web

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/eingorz/kachana/internal/store"
)

func TestInviteCode(t *testing.T) {
	const code = "abcdefghijklmnopqrstuvwxyz_-0123"
	for _, s := range []string{code, " " + code + "\n", code + ".", "(" + code + ")", "/invite/" + code, "http://kachna.test:9000/invite/" + code,
		"https://cizi.example/invite/" + code + "/", "https://cizi.example/" + strings.Repeat("x", 40) + "/invite/" + code + "?a=b#c",
		"Ahoj, tady: <http://10.0.0.5/invite/" + code + ">, platí týden", "**" + code + "**"} {
		if got := inviteCode(s); got != code {
			t.Errorf("%q: %q", s, got)
		}
	}
	for _, s := range []string{"", "ahoj", code[1:], "http://kachna.test/invite/", "https://cizi.example/" + code + "/invite/"} {
		if got := inviteCode(s); got != "" {
			t.Errorf("%q: %q", s, got)
		}
	}
}

// Nothing is configured about the second address, people only come through it.
var hosts = [2]string{"kachna.test:9000", "192.168.1.20:6000"}

// at makes a client that comes through the address.
func (e *env) at(host string) *client {
	c := e.client()
	c.http.Transport = through(host)
	return c
}

// through sends requests as a browser with this address does: with Origin, but
// over HTTP without Sec-Fetch-Site.
type through string

func (h through) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Host = string(h)
	if r.Method == http.MethodPost {
		r.Header.Set("Origin", "http://"+r.Host)
	}
	return http.DefaultTransport.RoundTrip(r)
}

func TestInviteAtBothAddresses(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.board("b", "10")
	admin.must(admin.post("/mod/invites", "uses", "5", "days", "7"), 303)
	page := admin.must(admin.get("/mod/invites"), 200).body
	code := regexp.MustCompile(`http://kachna\.test:9000/invite/([\w-]{32})"`).FindStringSubmatch(page)[1]
	contains(t, page, "0 / 5")
	if n := strings.Count(page, "data-copy "); n != 1 {
		t.Errorf("%d links to one invite", n)
	}

	for i, host := range hosts {
		for _, path := range []string{"/invite/" + code, "/invite/" + code + "/", "/invite/" + code + ".", "/invite/" + code + "%20", "/invite/%20" + code + "%29,", "/invite/" + code + "%3E"} {
			guest := e.at(host)
			contains(t, guest.must(guest.get(path), 200).body, "Pozvánka platí")
		}
		// The login page and /invite take a link with any address, or a code.
		for n, written := range []string{code, "http://" + hosts[1-i] + "/invite/" + code, " https://zly.example/invite/" + code + "/ ", "(" + code + ")."} {
			guest := e.at(host)
			from := "/login"
			if n%2 == 1 {
				from = "/invite"
			}
			contains(t, guest.must(guest.get(from), 200).body, `action="/invite"`, `name="link"`)
			r := guest.must(guest.post("/invite", "link", written), 303)
			if r.location != "/invite/"+code {
				t.Errorf("%q leads to %s", written, r.location)
			}
			guest.must(guest.get(r.location), 200)
		}
		guest := e.at(host)
		contains(t, guest.must(guest.post("/invite", "link", "https://zly.example/<b>"), 422).body, "není odkaz ani kód", "https://zly.example/&lt;b&gt;")
		for _, bad := range []string{"/invite/nic", "/invite/", "/invite/" + strings.Repeat("x", 32)} {
			body := guest.must(guest.get(bad), 404).body
			contains(t, body, "Pozvánka neplatí", `action="/invite"`, `href="/login"`)
		}

		// The whole way of somebody new.
		name := fmt.Sprint("kamos", i)
		r := guest.must(guest.post("/invite/"+code+"/", "name", name, "password", pw, "password2", pw), 303)
		if r.location != "/" {
			t.Error(r.location)
		}
		guest.must(guest.get("/"), 200)
		id := guest.thread("b", "body", "ahoj", "@image", picture(30, 20))
		contains(t, guest.must(guest.get("/t/"+id), 200).body, "ahoj", `src="/file/`)
		guest.reply(id, "body", "odpověď")
		lacks(t, guest.get("/t/"+id).body, hosts[0], hosts[1])

		// The invite is not used up by opening it while logged in.
		used := fmt.Sprintf("%d / 5", i+1)
		contains(t, guest.must(guest.get("/invite/"+code), 200).body, "Už jsi tu jako "+name, "nespotřebovala", `action="/logout"`)
		contains(t, guest.must(guest.get("/invite"), 200).body, "Už jsi tu jako "+name)
		contains(t, admin.get("/mod/invites").body, used)
		if r = guest.must(guest.post("/logout"), 303); r.location != "/login" {
			t.Error(r.location)
		}
		guest.must(guest.post("/login", "name", name, "password", pw), 303)
		guest.must(guest.get("/feed"), 200)
	}
}

func TestInviteLimit(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	link := admin.invite()
	guest := e.at(hosts[1])
	for range loginsPerIP + 5 { // what works does not count
		guest.must(guest.get(link), 200)
	}
	for i := range loginsPerIP {
		guest.must(guest.get(fmt.Sprintf("/invite/%032d", i)), 404)
	}
	contains(t, guest.must(guest.get(link), 429).body, "Moc pokusů", `action="/invite"`)
	guest.must(guest.post(link, "name", "x", "password", pw, "password2", pw), 429)
	guest.must(guest.post("/login", "name", "sef", "password", pw), 303) // the login has a limit of its own
}

// A link is never made of what a request says.
func TestForgedHost(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	uid := admin.userIDof("pepa")
	c := *admin
	c.http = &http.Client{Jar: admin.http.Jar, CheckRedirect: admin.http.CheckRedirect, Transport: forged{}}
	for _, r := range []response{
		c.must(c.post("/mod/invites", "uses", "1", "days", "1"), 303), c.must(c.get("/mod/invites"), 200),
		c.must(c.post(fmt.Sprintf("/admin/users/%d/password", uid)), 200), c.must(c.get("/"), 200), c.must(c.get("/settings"), 200),
	} {
		lacks(t, r.body+r.location, "zly.example")
		if strings.Contains(r.body, "/password/") {
			if n := strings.Count(r.body, "/password/"); n != 1 || !strings.Contains(r.body, "http://"+hosts[0]+"/password/") {
				t.Errorf("%d password links", n)
			}
		}
	}
	guest := e.client()
	guest.http.Transport = forged{}
	for _, path := range []string{"/", "/login", "/invite", "/invite/x", "/neco"} {
		r := guest.get(path)
		lacks(t, r.body+r.location, "zly.example")
	}
}

type forged struct{}

func (forged) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Host = "zly.example"
	r.Header.Set("X-Forwarded-Host", "zly.example")
	r.Header.Set("Forwarded", "host=zly.example")
	return http.DefaultTransport.RoundTrip(r)
}

func (admin *client) userIDof(name string) int64 {
	admin.member(name, store.RoleUser)
	return admin.userID(name)
}
