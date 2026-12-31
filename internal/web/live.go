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
	streamsPerUser = 20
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

	known := map[int64][32]byte{} // what the browser shows
	prev, up, err := q.liveState(id, known)
	if err != nil {
		return err
	}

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
		}
		if err = q.authenticate(); err != nil {
			break
		}
		if q.user == nil {
			send("event: end\ndata:\n\n")
			return nil
		}
		var rev int64
		if rev, err = s.store.ThreadRev(q.Context(), id); err == nil && rev != prev {
			if prev, up, err = q.liveState(id, known); err == nil {
				err = event(up)
			}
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

// liveState renders the thread the way the page does and returns the posts
// that differ from known, which it updates.
func (q *request) liveState(id int64, known map[int64][32]byte) (int64, liveUpdate, error) {
	v, _, err := q.loadThread(id)
	if err != nil {
		return 0, liveUpdate{}, err
	}
	u := liveUpdate{Rev: v.Rev, IDs: []int64{}, Posts: []livePost{}}
	seen := map[int64]bool{}
	for _, p := range append([]postView{v.OP}, v.Posts...) {
		name, view := "post", any(p)
		if p.IsOP {
			name, view = "op", v
		}
		html, err := q.part(name, view)
		if err != nil {
			return 0, u, err
		}
		seen[p.ID] = true
		u.IDs = append(u.IDs, p.ID)
		if sum := sha256.Sum256([]byte(html)); known[p.ID] != sum {
			known[p.ID] = sum
			u.Posts = append(u.Posts, livePost{p.ID, html})
		}
	}
	for n := range known {
		if !seen[n] {
			delete(known, n)
		}
	}
	if u.Status, err = q.part("thread-status", v); err != nil {
		return 0, u, err
	}
	if u.Gallery, err = q.part("gallery", v); err != nil {
		return 0, u, err
	}
	u.Closed, err = q.part("thread-closed", v)
	return v.Rev, u, err
}
