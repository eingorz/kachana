package web

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/eingorz/kachana/internal/emotes"
	"github.com/eingorz/kachana/internal/media"
	"github.com/eingorz/kachana/internal/store"
)

const reactionsPerMinute = 60

// reactPage offers all reactions for one post. The script shows only the
// picker from it, next to the post.
func (s *Server) reactPage(q *request) error {
	id, err := q.id("id")
	if err != nil {
		return err
	}
	v, err := q.postView(id)
	if err != nil {
		return err
	}
	if v.Deleted {
		return errNotFound
	}
	all, err := s.store.Reactions(q.Context())
	if err != nil {
		return err
	}
	mine := map[int64]bool{}
	for _, r := range v.Reactions {
		mine[r.ID] = r.Mine
	}
	var pick []store.ReactionCount
	for _, r := range all {
		if !r.Retired {
			pick = append(pick, store.ReactionCount{Reaction: r, Mine: mine[r.ID]})
		}
	}
	return q.render(http.StatusOK, "react", q.T("react.title"), struct {
		Post postView
		Pick []store.ReactionCount
	}{v, pick})
}

// react handles the buttons under a post: add=<id> or remove=<id>.
func (s *Server) react(q *request) error {
	id, err := q.id("id")
	if err != nil {
		return err
	}
	field := "add"
	if q.PostFormValue("remove") != "" {
		field = "remove"
	}
	reaction, err := strconv.ParseInt(q.PostFormValue(field), 10, 64)
	if err != nil {
		return errBadInput
	}
	if !s.reacting.Take(strconv.FormatInt(q.user.ID, 10), reactionsPerMinute) {
		return httpError{http.StatusTooManyRequests, "error.react_limit"}
	}
	if err := s.store.React(q.Context(), id, q.user.ID, reaction, field == "add"); err != nil {
		return err
	}
	v, err := q.postView(id)
	if err != nil {
		return err
	}
	if q.Header.Get("X-Fragment") != "" {
		return q.renderPart(http.StatusOK, "reactions", v)
	}
	return q.redirect("/t/" + strconv.FormatInt(v.ThreadID, 10) + "#p" + strconv.FormatInt(id, 10))
}

// Administration

func (s *Server) reactionsPage(q *request) error { return q.showReactions(nil) }

type reactionRow struct {
	store.Reaction
	Mover mover
}

func (q *request) showReactions(formErr error) error {
	list, err := q.s.store.Reactions(q.Context())
	if err != nil {
		return err
	}
	order := store.ReactionOrder(list)
	rows := make([]reactionRow, len(list))
	for i, r := range list {
		rows[i] = reactionRow{r, mover{Item: "r" + strconv.FormatInt(r.ID, 10), Name: ":" + r.Name + ":", First: i == 0, Last: i == len(order)-1}}
	}
	return q.renderErr(formStatus(formErr), "reactions", q.T("reactions.title"), struct {
		List  []reactionRow
		Order string
	}{rows, strings.Join(order, " ")}, formErr)
}

// saveReaction creates one when the form has no id.
func (s *Server) saveReaction(q *request) error {
	r := store.Reaction{Name: strings.ToLower(strings.Trim(q.text("name"), ": ")), Position: store.SamePlace, Retired: q.PostFormValue("retired") != ""}
	r.ID, _ = strconv.ParseInt(q.PostFormValue("id"), 10, 64)
	if !emotes.ValidName(r.Name) {
		return q.showReactions(invalid("error.reaction_name"))
	}
	var err error
	if r.ID != 0 {
		err = s.store.SaveReaction(q.Context(), r)
	} else {
		var data media.Source
		if data, err = q.upload("image"); err != nil {
			return q.showReactions(err)
		}
		if data == nil {
			return q.showReactions(invalid("error.reaction_image"))
		}
		var im *media.Image
		if im, err = q.cropped(data, media.Sticker); err != nil {
			if errors.Is(err, media.ErrType) || errors.Is(err, media.ErrBytes) || errors.Is(err, media.ErrPixels) {
				return q.showReactions(invalid("error.reaction_image"))
			}
			return q.showReactions(imageError(err))
		}
		err = s.store.AddReaction(q.Context(), r.Name, r.Position, im)
	}
	if errors.Is(err, store.ErrNameTaken) {
		return q.showReactions(invalid("error.reaction_taken"))
	}
	if err != nil {
		return err
	}
	return q.redirect("/admin/reactions?ok=saved")
}
