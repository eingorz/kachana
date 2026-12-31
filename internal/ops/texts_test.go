package ops

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Every literal key must exist and both languages must take the same values.
func TestTextKeys(t *testing.T) {
	t.Parallel()
	verb := regexp.MustCompile(`%[a-z]`)
	for key, s := range texts {
		if a, b := verb.FindAllString(s[0], -1), verb.FindAllString(s[1], -1); s[0] == "" || strings.Join(a, "") != strings.Join(b, "") {
			t.Errorf("%s: %v and %v", key, a, b)
		}
	}
	for command := range options {
		if _, ok := texts["help."+command]; !ok {
			t.Errorf("no help for %s", command)
		}
	}
	use := regexp.MustCompile(`"((?:err|step|ok|help|usage)\.[a-z]+)"`)
	files, _ := filepath.Glob("*.go")
	n := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "texts.go" {
			continue
		}
		b, err := os.ReadFile(f)
		check(t, err)
		for _, m := range use.FindAllSubmatch(b, -1) {
			n++
			if _, ok := texts[string(m[1])]; !ok {
				t.Errorf("%s uses unknown key %s", f, m[1])
			}
		}
	}
	if n < 40 {
		t.Errorf("only %d keys found", n)
	}
}
