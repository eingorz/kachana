package web

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/eingorz/kachana/internal/store"
)

func offered(t *testing.T, c *client, query string) string {
	t.Helper()
	var out []string
	for _, m := range regexp.MustCompile(`data-name="([^"]+)"`).FindAllStringSubmatch(c.must(c.get("/people?q="+query), 200).body, -1) {
		out = append(out, m[1])
	}
	return strings.Join(out, " ")
}

func TestPeopleForMentions(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.board("b", "10")
	franta, moda := admin.member("Franta", store.RoleUser), admin.member("moda", store.RoleMod)
	for _, n := range []string{"Frída", "alfred", "František", "řízek.2", "Žofie"} {
		admin.member(n, store.RoleUser)
	}
	for query, want := range map[string]string{
		"fr": "Franta František Frída alfred", "FRI": "Frída", "fri": "Frída", "FRÍ": "Frída", "riz": "řízek.2", "zof": "Žofie", "red": "alfred",
		"": "alfred Franta František Frída moda řízek.2 sef Žofie", "nikdo": "", "%25": "", "sef": "sef",
	} {
		if got := offered(t, franta, query); got != want {
			t.Errorf("%q offers %q, want %q", query, got, want)
		}
	}
	contains(t, franta.get("/people?q=fr").body, `role="option"`, `id="person0"`, "4 lidé", "Lidé k označení")
	contains(t, franta.get("/people?q=nikdo").body, "Nikdo takový tu není")
	guest := e.client()
	guest.must(guest.get("/people?q=f"), 303)
	franta.must(franta.get("/people?q="+strings.Repeat("x", 200)), 400)

	// A ban is known to moderators only, so the list must not show it.
	before := offered(t, franta, "")
	moda.must(moda.post(fmt.Sprintf("/mod/users/%d/ban", e.userID("alfred")), "days", "1"), 303)
	if got := offered(t, franta, ""); got != before {
		t.Errorf("after a ban: %q", got)
	}
	// Everyone who is offered can really be mentioned.
	for _, n := range strings.Fields(before) {
		id := admin.thread("b", "body", "ahoj @"+n+" jak je")
		contains(t, article(t, franta.get("/t/"+id).body, id), `class="mention"`, ">@"+n+"</a>")
		e.setClock(e.clock.Add(1e9 * 60))
	}
	for i := range 20 {
		if _, err := e.st.Register(t.Context(), strings.TrimPrefix(admin.invite(), "/invite/"), fmt.Sprintf("host%02d", i), ""); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Fields(offered(t, franta, "host")); len(got) != peopleOffered || got[0] != "host00" {
		t.Error(got)
	}
}

// Neither the offer nor its order may change with who writes in a thread, under
// a name or without one.
func TestPeopleSayNothingAboutAuthors(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.board("b", "10")
	a, b := admin.member("alice", store.RoleUser), admin.member("bob", store.RoleUser)
	viewer, moda := admin.member("divak", store.RoleUser), admin.member("moda", store.RoleMod)
	look := func() (all []string) {
		for _, c := range []*client{viewer, moda, admin} {
			for _, query := range []string{"", "a", "b", "o"} {
				all = append(all, offered(t, c, query), offered(t, c, query+"&thread=1"))
			}
		}
		return
	}
	before := look()
	op := b.thread("b", "body", "x", "as", "anon")
	for range 5 {
		b.reply(op, "body", "x", "as", "anon")
	}
	a.reply(op, "body", "x", "as", "name")
	if after := look(); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Errorf("the offer changed:\n%v\n%v", before, after)
	}
}
