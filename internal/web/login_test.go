package web

import (
	"fmt"
	"reflect"
	"testing"
)

// Made-up names must not fill the memory once the address has used up its
// attempts.
func TestLoginCountersAreBounded(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.setup()
	guest := e.client()
	counters := func() int { return reflect.ValueOf(e.app.logins).Elem().FieldByName("hits").Len() }
	before := counters()
	for i := range loginsPerIP + 20 {
		want := 401
		if i >= loginsPerIP {
			want = 429
		}
		guest.must(guest.post("/login", "name", fmt.Sprint("jmeno", i), "password", "x"), want)
	}
	if n := counters() - before; n > 1+2*loginsPerIP {
		t.Errorf("%d counters for %d attempts", n, loginsPerIP)
	}
}
