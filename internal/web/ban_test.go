package web

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/eingorz/kachana/internal/store"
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

func TestLowerRoleTakesBackInvitesAndLinks(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	second, mod := admin.member("druhy", store.RoleAdmin), admin.member("moda", store.RoleMod)
	admin.member("pepa", store.RoleUser)
	link := func(by *client, name string) string {
		body := by.must(by.post(fmt.Sprintf("/admin/users/%d/password", e.userID(name))), 200).body
		return regexp.MustCompile(`/password/[\w-]+`).FindString(body)
	}
	role := func(name, role string) {
		admin.must(admin.post(fmt.Sprintf("/admin/users/%d/role", e.userID(name)), "role", role), 303)
	}
	guest := e.client()
	toAdmin, toUser, mine := link(second, "sef"), link(second, "pepa"), link(admin, "moda")
	fromAdmin, fromMod, other := second.invite(), mod.invite(), admin.invite()

	role("moda", "admin") // higher changes nothing
	guest.must(guest.get(fromMod), 200)
	role("moda", "mod")
	guest.must(guest.get(fromMod), 404)
	guest.must(guest.get(fromAdmin), 200)
	guest.must(guest.get(toAdmin), 200)

	role("druhy", "mod")
	guest.must(guest.get(fromAdmin), 404)
	for _, l := range []string{toAdmin, toUser} {
		guest.must(guest.get(l), 404)
		guest.must(guest.post(l, "password", "ukradene1", "password2", "ukradene1"), 404)
	}
	admin.login()
	guest.must(guest.get(other), 200)
	guest.must(guest.get(mine), 200)

	// A moderator loses the invites too.
	again := second.invite()
	role("druhy", "user")
	guest.must(guest.get(again), 404)
}
