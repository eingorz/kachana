// Package push sends Web Push notifications (RFC 8030, 8188, 8291, 8292) and
// serves the files that make the site an installable app.
package push

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

const (
	workers     = 8 // requests at once, at most one for each person
	eventQueue  = 256
	userQueue   = 200 // messages waiting for one person, on all devices
	sendTimeout = 7 * time.Second
	maxWaiting  = 1024 // deliveries waiting for a retry
	maxAttempts = 6
	maxDelay    = time.Hour
	ttl         = 24 * time.Hour // how long the push service keeps a message
	testPause   = 10 * time.Second
)

type Config struct {
	Store Store
	// Instance returns the current settings; it is called for every use, so
	// renaming works without a restart.
	Instance func(context.Context) (Instance, error)
	// PublicURL is the address of the site. Push services get it as contact.
	PublicURL *url.URL
	Log       *log.Logger
	// Client is for tests; nil means one that reaches public addresses only.
	Client *http.Client
}

// Service sends notifications in the background.
type Service struct {
	Config
	vapid     *vapid
	client    *http.Client
	baseDelay time.Duration

	ctx     context.Context
	stop    context.CancelFunc
	done    sync.WaitGroup
	events  chan work
	slots   chan struct{}
	waiting atomic.Int64

	queueMu sync.Mutex
	queues  map[int64][]job // by user; present while somebody works on it

	testMu sync.Mutex
	tested map[int64]time.Time
}

// work is an event, or a test message when testFor is set.
type work struct {
	Event
	testFor int64
}

type job struct {
	user    int64
	sub     Subscription
	body    []byte
	urgent  bool
	attempt int // finished attempts
}

// New loads the VAPID key, creating it on the first start, and starts the
// workers. Changing the key later would invalidate every subscription.
func New(ctx context.Context, cfg Config) (*Service, error) {
	s, err := newService(ctx, cfg)
	if err != nil {
		return nil, err
	}
	s.start()
	return s, nil
}

func newService(ctx context.Context, cfg Config) (*Service, error) {
	fresh, err := newVAPIDKey()
	if err != nil {
		return nil, err
	}
	key, err := cfg.Store.VAPIDKey(ctx, fresh)
	if err != nil {
		return nil, err
	}
	// Apple refuses contacts that are not a real https or mailto address.
	subject := ""
	if u := cfg.PublicURL; u != nil && u.Scheme == "https" {
		subject = u.Scheme + "://" + u.Host
	}
	v, err := newVAPID(key, subject)
	if err != nil {
		return nil, fmt.Errorf("push key: %w", err)
	}
	if cfg.Log == nil {
		cfg.Log = log.Default()
	}
	s := &Service{Config: cfg, vapid: v, client: newClient(publicAddr), baseDelay: 10 * time.Second,
		events: make(chan work, eventQueue), slots: make(chan struct{}, workers), queues: map[int64][]job{}, tested: map[int64]time.Time{}}
	if cfg.Client != nil {
		s.client = cfg.Client
	}
	s.ctx, s.stop = context.WithCancel(context.Background())
	return s, nil
}

func (s *Service) start() {
	s.done.Go(func() {
		for {
			select {
			case <-s.ctx.Done():
				return
			case w := <-s.events:
				if err := s.dispatch(w); err != nil && s.ctx.Err() == nil {
					s.Log.Printf("push: %v", err)
				}
			}
		}
	})
}

// queue hands a message over for delivery. Everybody has a line of their own
// that sends one message at a time, and all lines take turns for the slots: a
// person whose devices do not answer delays nobody else.
func (s *Service) queue(j job) {
	s.queueMu.Lock()
	defer s.queueMu.Unlock()
	if s.ctx.Err() != nil {
		return
	}
	line, working := s.queues[j.user]
	if len(line) >= userQueue {
		s.Log.Print("push: too many messages wait for one person, one dropped")
		return
	}
	s.queues[j.user] = append(line, j)
	if !working {
		s.done.Go(func() { s.work(j.user) })
	}
}

func (s *Service) work(user int64) {
	for {
		select {
		case <-s.ctx.Done():
			return
		case s.slots <- struct{}{}:
		}
		s.queueMu.Lock()
		j := s.queues[user][0]
		s.queues[user] = s.queues[user][1:]
		s.queueMu.Unlock()
		s.deliver(j)
		<-s.slots

		s.queueMu.Lock()
		empty := len(s.queues[user]) == 0
		if empty {
			delete(s.queues, user)
		}
		s.queueMu.Unlock()
		if empty {
			return
		}
	}
}

// Close stops sending. The queue lives in memory, so what waits is lost.
func (s *Service) Close() {
	s.queueMu.Lock() // nothing new starts after this
	s.stop()
	s.queueMu.Unlock()
	s.done.Wait()
	s.client.CloseIdleConnections()
}

// Notify queues notifications about a new post. It never blocks; when the
// queue is full, the event is dropped and logged.
func (s *Service) Notify(e Event) { s.enqueue(work{Event: e}) }

// Test queues a message to all devices of a user. It reports false when the
// last one was moments ago.
func (s *Service) Test(user int64) bool {
	s.testMu.Lock()
	defer s.testMu.Unlock()
	now := time.Now()
	if now.Sub(s.tested[user]) < testPause {
		return false
	}
	s.tested[user] = now
	s.enqueue(work{testFor: user})
	return true
}

func (s *Service) enqueue(w work) {
	select {
	case s.events <- w:
	default:
		s.Log.Print("push: queue is full, event dropped")
	}
}

// recipients decides who hears about an event and why. Everyone gets at most
// one notification and the author none.
func (s *Service) recipients(ctx context.Context, e Event) (map[int64]Kind, error) {
	out := map[int64]Kind{}
	add := func(k Kind, users []int64, err error) error {
		if err != nil {
			return err
		}
		for _, u := range users {
			if u == e.AuthorID || out[u] != "" {
				continue
			}
			p, err := s.Store.Prefs(ctx, u)
			if err != nil {
				return err
			}
			if k == Reply && p.Replies || k == Mention && p.Mentions || k == Thread && p.Threads {
				out[u] = k
			}
		}
		return nil
	}
	// Whoever opened the thread hears about every reply in it. The map keeps
	// it to one notification when they are quoted as well.
	answered := e.Quoted
	if e.PostID != e.ThreadID {
		answered = append(slices.Clone(answered), e.ThreadID)
	}
	users, err := s.Store.PostAuthors(ctx, answered)
	if err := add(Reply, users, err); err != nil {
		return nil, err
	}
	users, err = s.Store.UsersNamed(ctx, Mentions(e.Body))
	if err := add(Mention, users, err); err != nil {
		return nil, err
	}
	if e.PostID == e.ThreadID {
		users, err = s.Store.ThreadFollowers(ctx)
		if err := add(Thread, users, err); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Service) dispatch(w work) error {
	to := map[int64]Kind{w.testFor: test}
	if w.testFor == 0 {
		var err error
		if to, err = s.recipients(s.ctx, w.Event); err != nil {
			return err
		}
	}
	if len(to) == 0 {
		return nil
	}
	in, err := s.Instance(s.ctx)
	if err != nil {
		return err
	}
	for user, kind := range to {
		devices, err := s.Store.Devices(s.ctx, user)
		if err != nil {
			return err
		}
		for _, d := range devices {
			lang := d.Lang
			if lang == "" {
				lang = in.Lang
			}
			body, err := newMessage(w.Event, kind, in, lang).encode()
			if err != nil {
				return err
			}
			s.queue(job{user: user, sub: d.Subscription, body: body, urgent: kind != Thread})
		}
	}
	return nil
}

// deliver makes one attempt. Logs name only the push service: an endpoint is
// a secret, and who got what could point to an anonymous author.
func (s *Service) deliver(j job) {
	// The user may have logged out while the message waited.
	ok, err := s.Store.Active(s.ctx, j.user, j.sub.Endpoint)
	if err != nil {
		if s.ctx.Err() == nil {
			s.Log.Printf("push: %v", err)
		}
		return
	}
	if !ok {
		return
	}
	u, err := url.Parse(j.sub.Endpoint)
	if err != nil {
		return
	}
	status, after, err := s.send(j, u)
	j.attempt++
	switch {
	case s.ctx.Err() != nil:
	case status >= 200 && status < 300:
	case status == http.StatusNotFound || status == http.StatusGone:
		if err := s.Store.Unsubscribe(s.ctx, j.sub.Endpoint); err != nil {
			s.Log.Printf("push: %v", err)
		}
	case errors.Is(err, errBlocked):
		s.Log.Printf("push: %s: %v", u.Host, errBlocked)
	case err != nil || status == http.StatusRequestTimeout || status == http.StatusTooManyRequests || status >= 500:
		s.retry(j, u.Host, status, after)
	default: // redirects included
		s.Log.Printf("push: %s refused the message with status %d", u.Host, status)
	}
}

func (s *Service) send(j job, u *url.URL) (status int, after time.Duration, err error) {
	body, err := encrypt(j.body, j.sub.P256dh, j.sub.Auth)
	if err != nil {
		return 0, 0, err
	}
	auth, err := s.vapid.authorization(u.Scheme+"://"+u.Host, time.Now())
	if err != nil {
		return 0, 0, err
	}
	req, err := http.NewRequestWithContext(s.ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return 0, 0, err
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("TTL", strconv.Itoa(int(ttl.Seconds())))
	req.Header.Set("Urgency", "normal")
	if j.urgent {
		req.Header.Set("Urgency", "high")
	}
	res, err := s.client.Do(req)
	if err != nil {
		return 0, 0, err
	}
	defer res.Body.Close()
	io.Copy(io.Discard, io.LimitReader(res.Body, 4<<10)) // lets the connection be reused
	return res.StatusCode, retryAfter(res.Header.Get("Retry-After"), time.Now()), nil
}

func (s *Service) retry(j job, host string, status int, after time.Duration) {
	if j.attempt >= maxAttempts {
		s.Log.Printf("push: %s: giving up after %d attempts, last status %d", host, j.attempt, status)
		return
	}
	if s.waiting.Add(1) > maxWaiting {
		s.waiting.Add(-1)
		s.Log.Print("push: too many deliveries wait for a retry, one dropped")
		return
	}
	delay := s.baseDelay
	for range j.attempt - 1 {
		delay *= 3
	}
	delay += rand.N(delay/2 + 1)
	delay = min(max(delay, after), maxDelay)
	time.AfterFunc(delay, func() {
		defer s.waiting.Add(-1)
		s.queue(j)
	})
}

// retryAfter parses seconds or a date; 0 means nothing usable.
func retryAfter(v string, now time.Time) time.Duration {
	if n, err := strconv.Atoi(v); err == nil {
		return time.Duration(min(max(n, 0), int(maxDelay.Seconds()))) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		return min(max(t.Sub(now), 0), maxDelay)
	}
	return 0
}
