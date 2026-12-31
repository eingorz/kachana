package i18n

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestLanguagesMatch(t *testing.T) {
	verb := regexp.MustCompile(`%(\[\d\])?[a-z]`)
	for key, cs := range texts["cs"] {
		en, ok := texts["en"][key]
		if !ok {
			t.Errorf("%s is missing in en.json", key)
		}
		if strings.HasPrefix(key, "count.") || key == "board.omitted" {
			cs, _, _ = strings.Cut(cs, "|")
			en, _, _ = strings.Cut(en, "|")
		}
		if a, b := verb.FindAllString(cs, -1), verb.FindAllString(en, -1); strings.Join(a, "") != strings.Join(b, "") {
			t.Errorf("%s: %v and %v", key, a, b)
		}
	}
	for key := range texts["en"] {
		if !Has(key) {
			t.Errorf("%s is missing in cs.json", key)
		}
	}
}

// Every literal key used in the code and templates must exist.
func TestUsedKeysExist(t *testing.T) {
	use := []*regexp.Regexp{
		regexp.MustCompile(`(?:\bT|\bt|\bN|invalid)\s?\(?"([a-z]+\.[a-z_.]*[a-z_])"`),
		regexp.MustCompile(`httpError\{[\w.]+, "([a-z_.]*[a-z_])"`),
		regexp.MustCompile(`= "(cli\.reason\.[a-z_]+)"`),
	}
	n := 0
	for _, root := range []string{"../../internal", "../../cmd"} {
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if d != nil && d.IsDir() && d.Name() == "ops" {
				return filepath.SkipDir // has its own texts and the same test for them
			}
			if err != nil || d.IsDir() || strings.HasSuffix(p, "_test.go") || !(strings.HasSuffix(p, ".go") || strings.HasSuffix(p, ".html")) {
				return err
			}
			b, err := os.ReadFile(p)
			for _, re := range use {
				for _, m := range re.FindAllSubmatch(b, -1) {
					n++
					if !Has(string(m[1])) {
						t.Errorf("%s uses unknown key %s", p, m[1])
					}
				}
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if n < 150 {
		t.Errorf("only %d keys found, the patterns are probably out of date", n)
	}
}

func TestPlurals(t *testing.T) {
	for n, want := range map[int]string{0: "0 odpovědí", 1: "1 odpověď", 2: "2 odpovědi", 5: "5 odpovědí"} {
		if got := N("cs", "count.replies", n); got != want {
			t.Errorf("%d: %s", n, got)
		}
	}
	if N("en", "count.replies", 1) != "1 reply" || N("en", "count.replies", 3) != "3 replies" {
		t.Error("english plurals")
	}
}
