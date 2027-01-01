package web

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/eingorz/kachana/internal/store"
)

const (
	// Every beat also checks the login, which ends without any event when a
	// session expires. It keeps proxies from closing a quiet connection too.
	liveBeat       = 20 * time.Second
	liveWrite      = 15 * time.Second // for a client that stopped reading
	streamsPerUser = 6                // a browser is connected only from its visible tab

	// After an update a stream rests for some multiple of the time the update
	// took. In an ordinary thread nobody can tell, in one with thousands of
	// posts several changes come together.
	liveRest    = 20
	liveRestMax = 3 * time.Second
)

// hub wakes open streams after something changed. It carries no content: each
// stream looks up what its own viewer may see, the same way as the page does.
type hub struct {
	mu      sync.Mutex
	streams map[chan struct{}]int64 // user
	closed  chan struct{}
	once    sync.Once
}

func newHub() *hub {
	return &hub{streams: map[chan struct{}]int64{}, closed: make(chan struct{})}
}

func (h *hub) join(user int64) (chan struct{}, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, u := range h.streams {
		if u == user {
			n++
		}
	}
	if n >= streamsPerUser {
		return nil, false
	}
	c := make(chan struct{}, 1)
	h.streams[c] = user
	return c, true
}

func (h *hub) leave(c chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.streams, c)
}

// wake never blocks: a stream that is already due looks only once.
func (h *hub) wake() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.streams {
		select {
		case c <- struct{}{}:
		default:
		}
	}
}

func (h *hub) close() { h.once.Do(func() { close(h.closed) }) }

// EndStreams disconnects everyone who watches a thread. Without it a graceful
// shutdown would wait for them; browsers reconnect on their own.
func (s *Server) EndStreams() { s.live.close() }

// livePost and liveUpdate are what the script in app.js works with.
type livePost struct {
	ID   int64  `json:"id"`
	HTML string `json:"html"`
}

type liveUpdate struct {
	Rev    int64      `json:"rev"`
	IDs    []int64    `json:"ids"`   // every post there is, in order
	Posts  []livePost `json:"posts"` // new and changed ones
	Status string     `json:"status"`
	Closed string     `json:"closed"` // "" when it is possible to reply
	// Pictures of the replies, as small links to them.
	Gallery string `json:"gallery"`
}

// liveThread is GET /t/{id}/live?rev=N, a stream of server-sent events. N is
// the state the page was rendered from.
func (s *Server) liveThread(q *request) error {
	id, err := q.id("id")
	if err != nil {
		return err
	}
	have, err := strconv.ParseInt(q.URL.Query().Get("rev"), 10, 64)
	if err != nil {
		return errBadInput
	}
	// Set by the browser when it reconnects.
	if n, err := strconv.ParseInt(q.Header.Get("Last-Event-ID"), 10, 64); err == nil {
		have = n
	}
	wake, ok := s.live.join(q.user.ID)
	if !ok {
		return httpError{http.StatusTooManyRequests, "error.streams"}
	}
	defer s.live.leave(wake)

	var shown liveShown
	started := time.Now()
	prev, up, err := q.liveState(id, &shown, have)
	if err != nil {
		return err
	}
	rest := time.Now().Add(min(liveRest*time.Since(started), liveRestMax))

	out := http.NewResponseController(q.w)
	send := func(text string) error {
		if err := out.SetWriteDeadline(time.Now().Add(liveWrite)); err != nil {
			return err
		}
		if _, err := q.w.Write([]byte(text)); err != nil {
			return err
		}
		return out.Flush()
	}
	event := func(u liveUpdate) error {
		b, err := json.Marshal(u)
		if err != nil {
			return err
		}
		return send(fmt.Sprintf("id: %d\ndata: %s\n\n", u.Rev, b))
	}
	h := q.w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("X-Accel-Buffering", "no") // nginx
	// The whole-request deadline of the server does not fit a stream.
	if err := out.SetReadDeadline(time.Time{}); err != nil {
		return err
	}
	q.w.WriteHeader(http.StatusOK)
	if prev != have {
		err = event(up) // the page is older, so it gets everything
	} else {
		err = send(": ok\n\n")
	}

	beat := time.NewTicker(liveBeat)
	defer beat.Stop()
	later := time.NewTimer(time.Hour) // the end of a rest
	defer later.Stop()
	for err == nil {
		quiet := false
		select {
		case <-q.Context().Done():
			return nil
		case <-s.live.closed:
			return nil
		case <-beat.C:
			quiet = true
		case <-wake:
		case <-later.C:
		}
		// Even while it rests, a stream ends at once with the login.
		if err = q.authenticate(); err != nil {
			break
		}
		if q.user == nil {
			send("event: end\ndata:\n\n")
			return nil
		}
		var rev int64
		if rev, err = s.store.ThreadRev(q.Context(), id); err == nil && rev != prev {
			if wait := time.Until(rest); wait > 0 {
				later.Reset(wait)
				continue
			}
			started := time.Now()
			if prev, up, err = q.liveState(id, &shown, prev); err == nil {
				err = event(up)
			}
			rest = time.Now().Add(min(liveRest*time.Since(started), liveRestMax))
		} else if err == nil && quiet {
			err = send(": beat\n\n")
		}
	}
	if errors.Is(err, store.ErrNotFound) {
		send("event: end\ndata:\n\n")
		return nil
	}
	// The headers are out, so there is no error page; the browser reconnects.
	if q.Context().Err() == nil {
		s.log.Printf("live: %v", err)
	}
	return nil
}

// liveShown is what the browser of one stream shows.
type liveShown struct {
	page    string // what all posts have in common
	posts   map[int64]shownPost
	pics    [32]byte
	gallery string
}

type shownPost struct {
	print [32]byte // of the view, to skip rendering
	html  [32]byte // zero until the post is rendered
}

// liveState finds out what differs from shown, which it updates, and renders
// only that, the way the page does. When the browser already has the current
// state, have, there is nothing to render.
func (q *request) liveState(id int64, shown *liveShown, have int64) (int64, liveUpdate, error) {
	v, _, err := q.loadThread(id)
	if err != nil {
		return 0, liveUpdate{}, err
	}
	u := liveUpdate{Rev: v.Rev, IDs: []int64{}, Posts: []livePost{}}
	first := shown.posts == nil
	skip := first && v.Rev == have
	page := fmt.Sprintf("%q %q %q %v %v %q", q.lang, q.csrf, q.settings.AnonName, q.user.ID, q.user.Role, v.OP.refs.emotes)
	if page != shown.page {
		shown.page = page
		for n, p := range shown.posts {
			p.print = [32]byte{}
			shown.posts[n] = p
		}
	}
	now := make(map[int64]shownPost, 1+len(v.Posts))
	pics := sha256.New()
	for _, p := range append([]postView{v.OP}, v.Posts...) {
		u.IDs = append(u.IDs, p.ID)
		was, known := shown.posts[p.ID]
		if !p.IsOP && p.File != nil {
			fmt.Fprintf(pics, "%d %+v\n", p.ID, *p.File)
		}
		is := shownPost{print: p.print()}
		// The first post carries parts of the thread, so it is always rendered.
		if !p.IsOP && (skip || known && is.print == was.print) {
			is.html = was.html
			now[p.ID] = is
			continue
		}
		name, view := "post", any(p)
		if p.IsOP {
			name, view = "op", v
		}
		html, err := q.part(name, view)
		if err != nil {
			return 0, u, err
		}
		if is.html = sha256.Sum256([]byte(html)); is.html != was.html {
			u.Posts = append(u.Posts, livePost{p.ID, html})
		}
		now[p.ID] = is
	}
	shown.posts = now
	if sum := [32]byte(pics.Sum(nil)); !skip && (shown.gallery == "" || sum != shown.pics) {
		if shown.gallery, err = q.part("gallery", v); err != nil {
			return 0, u, err
		}
		shown.pics = sum
	}
	u.Gallery = shown.gallery
	if u.Status, err = q.part("thread-status", v); err != nil {
		return 0, u, err
	}
	u.Closed, err = q.part("thread-closed", v)
	return v.Rev, u, err
}
