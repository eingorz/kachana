package web

import (
	"cmp"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/eingorz/kachana/internal/fold"
	"github.com/eingorz/kachana/internal/markup"
	"github.com/eingorz/kachana/internal/store"
)

const peopleOffered = 8

type person struct{ Name, AvatarKey string }

// findPeople picks people for an @mention: names that start with the query, then
// those that contain it, both by the alphabet. Nothing else may play a role.
// Any order by activity would hint at who writes anonymously.
func findPeople(all []*store.User, query string) []person {
	query = fold.String(query)
	type match struct {
		person
		folded string
		inside bool
	}
	var found []match
	for _, u := range all {
		name := fold.String(u.Name)
		if at := strings.Index(name, query); at >= 0 && markup.CanMention(u.Name) {
			found = append(found, match{person{u.Name, u.AvatarKey}, name, at > 0})
		}
	}
	slices.SortFunc(found, func(a, b match) int {
		if a.inside != b.inside {
			if a.inside {
				return 1
			}
			return -1
		}
		return cmp.Or(strings.Compare(a.folded, b.folded), strings.Compare(a.Name, b.Name))
	})
	out := make([]person, 0, peopleOffered)
	for _, m := range found[:min(len(found), peopleOffered)] {
		out = append(out, m.person)
	}
	return out
}

// people answers the script that helps with mentions.
func (s *Server) people(q *request) error {
	query := q.URL.Query().Get("q")
	if utf8.RuneCountInString(query) > maxSearch {
		return errBadInput
	}
	if !s.searching.Take(strconv.FormatInt(q.user.ID, 10), searchesPerMinute) {
		return httpError{http.StatusTooManyRequests, "error.search_limit"}
	}
	all, err := s.store.Users(q.Context())
	if err != nil {
		return err
	}
	return q.renderPart(http.StatusOK, "people", findPeople(all, query))
}
