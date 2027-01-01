package web

import (
	"strings"
	"testing"
)

// Which keys work on a page is known only to keys.js. The server sends the
// hints hidden, so that none of them promises what does not work.
func TestHintsOfKeysStartHidden(t *testing.T) {
	page, err := assets.ReadFile("templates/layout.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"move", "side", "Enter", "r", "back"} {
		_, tag, found := strings.Cut(string(page), `data-hint="`+name+`"`)
		tag, _, _ = strings.Cut(tag, "><kbd>")
		if !found || !strings.HasSuffix(tag, " hidden") {
			t.Errorf("the hint %q is not hidden: %q", name, tag)
		}
	}
}
