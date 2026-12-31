package web

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/eingorz/kachana/internal/feed"
	"github.com/eingorz/kachana/internal/store"
)

const (
	feedSeenPath = "/feed/seen"

	feedPage = 8
	// Cursors are padded, so their length says little about what is inside.
	cursorBlock = 512
)

// sealer encrypts feed cursors for one user. A cursor holds a counter shared by
// all users that grows with every post anyone looks at. Readable, it would tell
// who else is online and help to guess who wrote an anonymous post. The key
// lives as long as the process: after a restart the feed just opens anew.
type sealer struct{ cipher.AEAD }

func newSealer() sealer {
	key := make([]byte, 32)
	rand.Read(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		panic(err)
	}
	gcm, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		panic(err)
	}
	return sealer{gcm}
}

func (s sealer) seal(user int64, cursor string) string {
	cursor += strings.Repeat(" ", (cursorBlock-len(cursor)%cursorBlock)%cursorBlock)
	return base64.RawURLEncoding.EncodeToString(s.Seal(nil, nil, []byte(cursor), userData(user)))
}

func (s sealer) open(user int64, sealed string) (string, error) {
	b, err := base64.RawURLEncoding.DecodeString(sealed)
	if err == nil {
		b, err = s.Open(nil, nil, b, userData(user))
	}
	if err != nil || len(b) == 0 {
		return "", feed.ErrCursor
	}
	return strings.TrimRight(string(b), " "), nil
}

func userData(user int64) []byte { return []byte("feed " + strconv.FormatInt(user, 10)) }

// feedPost is a post on a screen of its own. Like postView, nothing in it
// depends on who wrote an anonymous post.
type feedPost struct {
	Post                      postView
	Board, BoardName, Subject string
	Closed                    bool
	Replies                   int // in the thread
}

type feedData struct {
	Posts []feedPost
	Next  string
}

// readFeed returns the page that follows the cursor in the address. The user
// always comes from the session.
func (q *request) readFeed() (feedData, error) {
	var d feedData
	cursor := q.URL.Query().Get("cursor")
	if cursor != "" {
		var err error
		if cursor, err = q.s.cursors.open(q.user.ID, cursor); err != nil {
			return d, err
		}
	}
	// A page can come out empty when all its posts were deleted this moment.
	for range 3 {
		p, err := feed.Get(q.Context(), q.s.store.Feed(), q.user.ID, cursor, q.s.seed(), feedPage)
		if err != nil {
			return d, err
		}
		cursor = p.Next
		posts, err := q.s.store.FeedPosts(q.Context(), p.Items)
		if err != nil {
			return d, err
		}
		plain := make([]store.Post, len(posts))
		for i, f := range posts {
			plain[i] = f.Post
		}
		views, err := q.viewPosts(0, plain...)
		if err != nil {
			return d, err
		}
		for i, f := range posts {
			d.Posts = append(d.Posts, feedPost{views[i], f.BoardSlug, f.BoardName, f.Subject, f.Closed, f.Replies})
		}
		if len(d.Posts) > 0 || len(p.Items) == 0 {
			break
		}
	}
	d.Next = q.s.cursors.seal(q.user.ID, cursor)
	return d, nil
}

func (s *Server) feed(q *request) error {
	d, err := q.readFeed()
	if errors.Is(err, feed.ErrCursor) {
		return q.redirect("/feed")
	}
	if err != nil {
		return err
	}
	return q.render(http.StatusOK, "feed", q.T("feed.title"), d)
}

// moreFeed is what the script in feed.js asks for.
func (s *Server) moreFeed(q *request) error {
	d, err := q.readFeed()
	if errors.Is(err, feed.ErrCursor) {
		// From before a restart or a new login. The script opens a new feed.
		q.w.WriteHeader(http.StatusGone)
		return nil
	}
	if err != nil {
		return err
	}
	html, err := q.part("feed-posts", d.Posts)
	if err != nil {
		return err
	}
	q.w.Header().Set("Content-Type", "application/json")
	return json.NewEncoder(q.w).Encode(struct {
		HTML string `json:"html"`
		Next string `json:"next"`
	}{html, d.Next})
}

// feedSeen records posts that were really on the screen.
func (s *Server) feedSeen(q *request) error {
	var ids []int64
	for _, v := range strings.Split(q.PostFormValue("posts"), ",") {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id < 1 || len(ids) == feed.MaxMark {
			return errBadInput
		}
		ids = append(ids, id)
	}
	if err := s.store.Feed().MarkSeen(q.Context(), q.user.ID, ids); err != nil {
		return err
	}
	q.w.WriteHeader(http.StatusNoContent)
	return nil
}

// replyPage is a reply form for one post outside its thread. The feed shows it
// in a dialog.
func (s *Server) replyPage(q *request) error {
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
	t, err := s.store.Thread(q.Context(), v.ThreadID)
	if err != nil {
		return err
	}
	if t.Locked || t.Archived {
		return httpError{http.StatusForbidden, "error.closed"}
	}
	f := q.form("/t/"+strconv.FormatInt(v.ThreadID, 10), false)
	f.Body = ">>" + strconv.FormatInt(id, 10) + "\n"
	return q.render(http.StatusOK, "reply", q.T("feed.reply"), struct {
		Post postView
		Form postForm
	}{v, f})
}
