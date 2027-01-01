package web

import (
	"fmt"
	"strings"
	"testing"
)

func TestBannedCannotReturnByTheSameInvite(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.must(admin.post("/mod/invites", "uses", "20", "days", "7"), 303)
	list, err := e.st.Invites(t.Context())
	if err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	link := "/invite/" + list[0].Token
	join := func(name string) *client {
		c := e.client()
		c.name = name
		c.must(c.post(link, "name", name, "password", pw, "password2", pw), 303)
		c.must(c.get("/"), 200)
		return c
	}
	friend := join("kamos")
	join("zly")
	ban := func(name string) string {
		r := admin.must(admin.post(fmt.Sprintf("/mod/users/%d/ban", e.userID(name)), "days", "0"), 303)
		return admin.get(r.location).body
	}
	contains(t, ban("zly"), "potřebuje novou")
	again := e.client()
	again.must(again.post(link, "name", "zly2", "password", pw, "password2", pw), 404)
	friend.must(friend.get("/"), 200) // the others stay
	friend.login()
	if body := ban("kamos"); strings.Contains(body, "potřebuje novou") || !strings.Contains(body, "má ban") {
		t.Error("the invite was gone already")
	}
}
