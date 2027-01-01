package demo

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/eingorz/kachana/internal/store"
)

func TestFill(t *testing.T) {
	t.Parallel()
	for _, lang := range []string{"cs", "en"} {
		t.Run(lang, func(t *testing.T) {
			t.Parallel()
			st, err := store.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			if err := Fill(t.Context(), st, lang); err != nil {
				t.Fatal(err)
			}
			now, err := st.Settings(t.Context())
			if err != nil || now.Lang != lang {
				t.Error(now.Lang, err)
			}
			all, err := st.Totals(t.Context())
			if err != nil || all.Users != 6 || all.Archived < 5 {
				t.Errorf("%+v %v", all, err)
			}
			if n, err := st.OpenReports(t.Context()); n != 1 || err != nil {
				t.Errorf("%d reports, %v", n, err)
			}
			if !strings.Contains(strings.Join(Accounts(lang), " "), "(mod)") {
				t.Error("no moderator among the accounts")
			}
		})
	}
}

func TestSamplesAreComplete(t *testing.T) {
	t.Parallel()
	if len(czech.threads) != len(english.threads) || len(czech.people) != len(english.people) {
		t.Error("the languages differ")
	}
	quote := regexp.MustCompile(`\{(\d+)\}`)
	for _, s := range []*sample{&czech, &english} {
		known := map[string]bool{}
		for _, p := range s.people {
			known[p.name] = true
		}
		for _, th := range s.threads {
			if th.posts[0].pic == "" {
				t.Errorf("a thread has no picture: %s", th.posts[0].body)
			}
			for i, p := range th.posts {
				if !known[strings.TrimPrefix(p.who, "?")] {
					t.Errorf("nobody is called %s", p.who)
				}
				for _, m := range quote.FindAllStringSubmatch(p.body, -1) {
					var n int
					fmt.Sscan(m[1], &n)
					if n >= i {
						t.Errorf("a post quotes a later one: %s", p.body)
					}
				}
			}
		}
	}
}
