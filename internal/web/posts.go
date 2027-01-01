package web

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/eingorz/kachana/internal/markup"
	"github.com/eingorz/kachana/internal/push"
	"github.com/eingorz/kachana/internal/store"
)

const (
	maxBody        = 10000
	maxSubject     = 100
	threadsPerPage = 15
	repliesOnBoard = 3
	postsPerMinute = 15
	archivePerPage = 50
)

// postView is all a template ever learns about a post. For an anonymous post
// RealName is filled in only when an admin is looking, and nothing else in the
// struct depends on who the author is.
type postView struct {
	ID         int64
	ThreadID   int64
	Name       string // empty for an anonymous or unknown author
	AvatarKey  string
	Role       store.Role
	AnonNumber int
	RealName   string
	File       *store.File
	CreatedAt  time.Time
	Deleted    bool
	IsOP       bool
	Mine       bool
	CanDelete  bool
	CanReply   bool
	CanReport  bool
	Backlinks  []int64
	Reactions  []store.ReactionCount

	// The text is rendered only when a template asks for it.
	body string
	refs known
}

func (v postView) HTML() template.HTML {
	return markup.Resolver{Quote: v.refs.quote, User: v.refs.user, Emote: v.refs.emote}.Render(v.body)
}

func (v postView) Excerpt() string { return markup.Excerpt(v.body, 160) }

// Preview has no numbers at the start of a reply, they say nothing here.
func (v postView) Preview() template.HTML {
	return markup.Preview(leadingQuotes.ReplaceAllString(v.body, ""), 160)
}

// print is the same as long as the post looks the same, without rendering it:
// everything in the view and all that the text refers to.
func (v postView) print() [32]byte {
	h := sha256.New()
	if v.File != nil {
		fmt.Fprintf(h, "%+v\n", *v.File)
	}
	for _, id := range markup.Refs(v.body) {
		fmt.Fprintf(h, "%+v\n", v.refs.quote(id))
	}
	for _, name := range markup.Mentions(v.body) {
		fmt.Fprintf(h, "%q\n", v.refs.user(name))
	}
	v.File, v.refs = nil, known{}
	fmt.Fprintf(h, "%+v", v)
	return [32]byte(h.Sum(nil))
}

type threadView struct {
	ID        int64
	Rev       int64
	Board     string
	BoardName string
	Subject   string
	BumpedAt  time.Time
	Locked    bool
	Archived  bool
	Replies   int
	Images    int
	Omitted   int
	OP        postView
	Posts     []postView
}

func (t threadView) Closed() bool { return t.Locked || t.Archived }

func (t threadView) HasPicture() bool { return t.OP.File != nil && !t.OP.File.Missing }

// Gallery lists the replies with a picture or a video.
func (t threadView) Gallery() []postView {
	var out []postView
	for _, p := range t.Posts {
		if p.File != nil && !p.File.Missing {
			out = append(out, p)
		}
	}
	return out
}

// box is the size a picture is shown in.
type box struct{ Width, Height int }

// within shrinks a picture into w×h, whole and in its own shape; a small one
// stays as it is. The page knows the size before the file arrives, so nothing
// jumps.
func within(f *store.File, w, h int) box {
	b := box{f.Width, f.Height}
	if b.Width > w {
		b = box{w, max(1, (f.Height*w+f.Width/2)/f.Width)}
	}
	if b.Height > h {
		b = box{max(1, (f.Width*h+f.Height/2)/f.Height), h}
	}
	return b
}

// Pictures in posts fit into 264×176, on a phone into the width of the screen and
// a height of 260. The attributes of a picture hold the size for a phone; app.css
// makes it smaller elsewhere and needs to know which side decides.
const postHeight = 260

// high says that the height decides on a large screen.
func high(f *store.File) bool { return f.Height > 176 && 176*f.Width < 264*f.Height }

// tall pictures of a thread go under its text, or nobody would get to it.
func tall(f *store.File) bool { return f.Height > 600 && 10*f.Height > 14*f.Width }

// known is what the texts of some posts refer to.
type known struct {
	here    int64             // the thread the page shows, 0 = posts of several
	threads map[int64]int64   // by post
	users   map[string]string // names by lower-case name
	emotes  map[string]string // image keys by name
	counts  map[int64][]store.ReactionCount
}

func (k known) quote(id int64) markup.Quote {
	t, ok := k.threads[id]
	if !ok {
		return markup.Quote{}
	}
	q := markup.Quote{Href: "#p" + strconv.FormatInt(id, 10)}
	if t != k.here {
		q.Href, q.Label = "/t/"+strconv.FormatInt(t, 10)+q.Href, "→"
	} else if id == t {
		q.Label = "(OP)"
	}
	return q
}

func (k known) user(name string) string { return k.users[strings.ToLower(name)] }

func (k known) emote(name string) string {
	if key := k.emotes[name]; key != "" {
		return "/file/" + key
	}
	return ""
}

func viewPost(viewer *store.User, p store.Post, k known) postView {
	v := postView{
		ID: p.ID, ThreadID: p.ThreadID, AnonNumber: p.AnonNumber, File: p.File, CreatedAt: p.CreatedAt,
		Deleted: p.Deleted, Reactions: k.counts[p.ID], IsOP: p.ID == p.ThreadID, body: p.Body, refs: k,
	}
	if p.AnonNumber == 0 {
		v.Name, v.AvatarKey, v.Role = p.UserName, p.AvatarKey, p.Role
	} else if viewer.IsAdmin() {
		v.RealName = p.UserName
	}
	v.Mine = p.UserID != 0 && p.UserID == viewer.ID
	v.CanReport = !p.Deleted
	v.CanDelete = !p.Deleted && (v.Mine || viewer.IsMod())
	return v
}

// viewPosts converts posts for display. here is the thread the page shows, or
// 0 when posts of several threads are mixed.
func (q *request) viewPosts(here int64, posts ...store.Post) ([]postView, error) {
	k := known{here: here, emotes: map[string]string{}}
	var refs, ids []int64
	var names []string
	for _, p := range posts {
		ids = append(ids, p.ID)
		refs = append(refs, markup.Refs(p.Body)...)
		names = append(names, markup.Mentions(p.Body)...)
	}
	var err error
	if k.threads, err = q.s.store.ThreadsOf(q.Context(), refs); err != nil {
		return nil, err
	}
	if k.users, err = q.s.store.UsersNamed(q.Context(), names); err != nil {
		return nil, err
	}
	if k.counts, err = q.s.store.PostReactions(q.Context(), q.user.ID, ids); err != nil {
		return nil, err
	}
	emotes, err := q.s.store.Reactions(q.Context())
	if err != nil {
		return nil, err
	}
	for _, e := range emotes {
		k.emotes[e.Name] = e.Key
	}
	out := make([]postView, len(posts))
	for i, p := range posts {
		out[i] = viewPost(q.user, p, k)
	}
	return out, nil
}

// postView loads a single post, for places outside its thread.
func (q *request) postView(id int64) (postView, error) {
	p, err := q.s.store.Post(q.Context(), id)
	if err != nil {
		return postView{}, err
	}
	v, err := q.viewPosts(0, p)
	if err != nil {
		return postView{}, err
	}
	return v[0], nil
}

func (q *request) viewThread(t store.Thread, replies []store.Post, here int64) (threadView, error) {
	posts, err := q.viewPosts(here, append([]store.Post{t.OP}, replies...)...)
	if err != nil {
		return threadView{}, err
	}
	return threadView{ID: t.ID, Rev: t.Rev, Board: t.BoardSlug, BoardName: t.BoardName, Subject: t.Subject, BumpedAt: t.BumpedAt,
		Locked: t.Locked, Archived: t.Archived, Replies: t.Replies, Images: t.Images, Omitted: t.Replies - len(replies),
		OP: posts[0], Posts: posts[1:]}, nil
}

func (q *request) viewThreads(ts []store.Thread) ([]threadView, error) {
	out := make([]threadView, len(ts))
	for i, t := range ts {
		var err error
		if out[i], err = q.viewThread(t, nil, 0); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// postForm keeps what was typed when the form comes back with an error.
type postForm struct {
	Action  string
	Thread  bool // asks for a subject
	Subject string
	Body    string
	Anon    bool
}

func (q *request) form(action string, thread bool) postForm {
	return postForm{Action: action, Thread: thread, Anon: q.user.PostAnon}
}

// readPost validates the submitted form. The filled form is returned even
// with an error.
func (q *request) readPost(f postForm) (postForm, store.NewPost, error) {
	f.Subject, f.Body = q.text("subject"), q.text("body")
	switch q.PostFormValue("as") {
	case "anon":
		f.Anon = true
	case "name":
		f.Anon = false
	}
	np := store.NewPost{UserID: q.user.ID, Anon: f.Anon, Body: f.Body}
	if !q.s.posting.Take(strconv.FormatInt(q.user.ID, 10), postsPerMinute) {
		return f, np, invalid("error.post_limit")
	}
	if utf8.RuneCountInString(f.Body) > maxBody {
		return f, np, invalid("error.too_long", maxBody)
	}
	if utf8.RuneCountInString(f.Subject) > maxSubject {
		return f, np, invalid("error.too_long", maxSubject)
	}
	if err := q.attachment(&np); err != nil {
		return f, np, err
	}
	if f.Thread && np.Image == nil && np.Video == nil {
		return f, np, invalid("error.thread_file")
	}
	if f.Body == "" && np.Image == nil && np.Video == nil {
		return f, np, invalid("error.empty_post")
	}
	return f, np, nil
}

// Pages

func (s *Server) home(q *request) error {
	cats, err := s.store.Categories(q.Context())
	if err != nil {
		return err
	}
	active, err := s.store.ActiveThreads(q.Context(), 12)
	if err != nil {
		return err
	}
	views := make([]threadView, len(active))
	for i, t := range active {
		last, err := s.store.LastReplies(q.Context(), t.ID, 2)
		if err != nil {
			return err
		}
		if views[i], err = q.viewThread(t, last, 0); err != nil {
			return err
		}
	}
	activity, err := s.store.BoardActivity(q.Context(), s.store.Now().AddDate(0, 0, -7))
	if err != nil {
		return err
	}
	shown := cats[:0]
	for _, c := range cats {
		if len(c.Boards) > 0 {
			shown = append(shown, c)
		}
	}
	return q.render(http.StatusOK, "home", "", struct {
		Categories []store.Category
		Active     []threadView
		Activity   map[int64]int // posts in the last week by board
	}{shown, views, activity})
}

func (s *Server) rules(q *request) error {
	return q.render(http.StatusOK, "rules", q.T("rules.title"),
		markup.Render(q.settings.Rules, func(int64) markup.Quote { return markup.Quote{} }))
}

type boardData struct {
	Board   store.Board
	Tab     string
	Threads []threadView
	Prev    int
	Next    int
}

func (d boardData) boardSlug() string { return d.Board.Slug }

func pageNumber(q *request) int {
	n, err := strconv.Atoi(q.URL.Query().Get("page"))
	if err != nil || n < 1 || n > 1_000_000 {
		return 1
	}
	return n
}

func boardTitle(b store.Board) string { return "/" + b.Slug + "/ – " + b.Name }

func (s *Server) board(q *request) error {
	b, err := s.store.Board(q.Context(), q.PathValue("board"))
	if err != nil {
		return err
	}
	n := pageNumber(q)
	ts, err := s.store.LiveThreads(q.Context(), b.ID, threadsPerPage+1, (n-1)*threadsPerPage)
	if err != nil {
		return err
	}
	d := boardData{Board: b, Tab: "threads", Prev: n - 1}
	if len(ts) > threadsPerPage {
		ts, d.Next = ts[:threadsPerPage], n+1
	}
	for _, t := range ts {
		replies, err := s.store.LastReplies(q.Context(), t.ID, repliesOnBoard)
		if err != nil {
			return err
		}
		v, err := q.viewThread(t, replies, t.ID)
		if err != nil {
			return err
		}
		d.Threads = append(d.Threads, v)
	}
	return q.render(http.StatusOK, "board", boardTitle(b), d)
}

type newThreadData struct {
	Board string // the chosen one
	Form  postForm
}

func (d newThreadData) boardSlug() string { return d.Board }

func (s *Server) newThreadPage(q *request) error {
	return q.render(http.StatusOK, "new", q.T("board.new_thread"), newThreadData{q.URL.Query().Get("board"), q.form("/new", true)})
}

// newThread takes the board from the address or, on the page of its own, from
// the form.
func (s *Server) newThread(q *request) error {
	slug := q.PathValue("board")
	if slug == "" {
		slug = q.PostFormValue("board")
	}
	b, err := s.store.Board(q.Context(), slug)
	if err != nil {
		return err
	}
	f, np, err := q.readPost(q.form("/new", true))
	if err != nil {
		return q.renderErr(http.StatusUnprocessableEntity, "new", q.T("board.new_thread"), newThreadData{b.Slug, f}, err)
	}
	id, err := s.store.CreateThread(q.Context(), b.ID, f.Subject, np)
	if err != nil {
		return err
	}
	s.notify(q, id)
	return q.redirect("/t/" + strconv.FormatInt(id, 10))
}

func (s *Server) catalog(q *request) error {
	b, err := s.store.Board(q.Context(), q.PathValue("board"))
	if err != nil {
		return err
	}
	ts, err := s.store.LiveThreads(q.Context(), b.ID, -1, 0)
	if err != nil {
		return err
	}
	views, err := q.viewThreads(ts)
	if err != nil {
		return err
	}
	return q.render(http.StatusOK, "catalog", boardTitle(b), boardData{Board: b, Tab: "catalog", Threads: views})
}

func (s *Server) archive(q *request) error {
	b, err := s.store.Board(q.Context(), q.PathValue("board"))
	if err != nil {
		return err
	}
	n := pageNumber(q)
	ts, err := s.store.ArchivedThreads(q.Context(), b.ID, archivePerPage+1, (n-1)*archivePerPage)
	if err != nil {
		return err
	}
	d := boardData{Board: b, Tab: "archive", Prev: n - 1}
	if len(ts) > archivePerPage {
		ts, d.Next = ts[:archivePerPage], n+1
	}
	if d.Threads, err = q.viewThreads(ts); err != nil {
		return err
	}
	return q.render(http.StatusOK, "archive", boardTitle(b), d)
}

func (s *Server) thread(q *request) error {
	id, err := q.id("id")
	if err != nil {
		return err
	}
	return q.showThread(http.StatusOK, id, q.form("/t/"+strconv.FormatInt(id, 10), false), nil)
}

// loadThread returns the whole thread as the viewer sees it. Both the page and
// the live stream are made from this.
func (q *request) loadThread(id int64) (threadView, store.Thread, error) {
	// The rev is read before the posts. A change in between is then sent once
	// more by the stream instead of getting lost.
	t, err := q.s.store.Thread(q.Context(), id)
	if err != nil {
		return threadView{}, t, err
	}
	replies, err := q.s.store.Replies(q.Context(), id)
	if err != nil {
		return threadView{}, t, err
	}
	t.Replies = len(replies)
	v, err := q.viewThread(t, replies, id)
	if err != nil {
		return v, t, err
	}
	links, err := q.s.store.Backlinks(q.Context(), id)
	if err != nil {
		return v, t, err
	}
	v.OP.Backlinks, v.OP.CanReply = links[id], !v.Closed()
	for i := range v.Posts {
		v.Posts[i].Backlinks, v.Posts[i].CanReply = links[v.Posts[i].ID], !v.Closed()
	}
	return v, t, nil
}

func (q *request) showThread(status int, id int64, f postForm, formErr error) error {
	v, t, err := q.loadThread(id)
	if err != nil {
		return err
	}
	title := v.Subject
	if title == "" {
		title = markup.Excerpt(t.OP.Body, 50)
	}
	if title == "" {
		title = q.T("thread.untitled", id)
	}
	return q.renderErr(status, "thread", "/"+t.BoardSlug+"/ – "+title, threadData{v, f}, formErr)
}

type threadData struct {
	Thread threadView
	Form   postForm
}

func (d threadData) boardSlug() string { return d.Thread.Board }

func (s *Server) reply(q *request) error {
	id, err := q.id("id")
	if err != nil {
		return err
	}
	f, np, err := q.readPost(q.form("/t/"+strconv.FormatInt(id, 10), false))
	if err == nil {
		var post int64
		if post, err = s.store.CreateReply(q.Context(), id, np); err == nil {
			s.notify(q, post)
			return q.redirect("/t/" + strconv.FormatInt(id, 10) + "#p" + strconv.FormatInt(post, 10))
		}
	}
	if errors.Is(err, store.ErrClosed) {
		return httpError{http.StatusForbidden, "error.closed"}
	}
	var fe formError
	if errors.As(err, &fe) {
		return q.showThread(http.StatusUnprocessableEntity, id, f, err)
	}
	return err
}

// notify tells people about a new post. The post is stored by now, so a
// failure is only logged.
func (s *Server) notify(q *request, id int64) {
	p, err := s.store.Post(q.Context(), id)
	if err != nil {
		s.log.Printf("push: %v", err)
		return
	}
	t, err := s.store.Thread(q.Context(), p.ThreadID)
	if err != nil {
		s.log.Printf("push: %v", err)
		return
	}
	e := push.Event{PostID: p.ID, ThreadID: p.ThreadID, Board: t.BoardSlug, Subject: t.Subject, Body: p.Body,
		HasFile: p.File != nil, Quoted: markup.Refs(p.Body), AuthorID: p.UserID, AnonNumber: p.AnonNumber}
	if p.AnonNumber == 0 {
		e.AuthorName = p.UserName
	}
	s.push.Notify(e)
}

func (s *Server) gotoPost(q *request) error {
	id, err := q.id("id")
	if err != nil {
		return err
	}
	p, err := s.store.Post(q.Context(), id)
	if err != nil {
		return err
	}
	return q.redirect("/t/" + strconv.FormatInt(p.ThreadID, 10) + "#p" + strconv.FormatInt(id, 10))
}

func (s *Server) previewPost(q *request) error {
	id, err := q.id("id")
	if err != nil {
		return err
	}
	v, err := q.postView(id)
	if err != nil {
		return err
	}
	return q.renderPart(http.StatusOK, "post", v)
}

// deletePost serves both authors and moderators. A moderator removes a whole
// thread through deleteThread, not here.
func (s *Server) deletePost(q *request) error {
	id, err := q.id("id")
	if err != nil {
		return err
	}
	p, err := s.store.Post(q.Context(), id)
	if err != nil {
		return err
	}
	if p.UserID != q.user.ID && !q.user.IsMod() {
		return errForbidden
	}
	t, err := s.store.Thread(q.Context(), p.ThreadID)
	if err != nil {
		return err
	}
	gone, err := s.store.DeletePost(q.Context(), id)
	if err != nil {
		return err
	}
	if gone {
		return q.after("/b/" + t.BoardSlug)
	}
	return q.after("/t/" + strconv.FormatInt(p.ThreadID, 10))
}

func (s *Server) lockThread(q *request) error {
	id, err := q.id("id")
	if err != nil {
		return err
	}
	if err := s.store.SetLocked(q.Context(), id, q.PostFormValue("locked") == "1"); err != nil {
		return err
	}
	return q.redirect("/t/" + strconv.FormatInt(id, 10))
}

func (s *Server) deleteThread(q *request) error {
	id, err := q.id("id")
	if err != nil {
		return err
	}
	t, err := s.store.Thread(q.Context(), id)
	if err != nil {
		return err
	}
	if err := s.store.DeleteThread(q.Context(), id); err != nil {
		return err
	}
	return q.after("/b/" + t.BoardSlug)
}

func (s *Server) profile(q *request) error {
	u, err := s.store.UserByName(q.Context(), q.PathValue("name"))
	if err != nil {
		return err
	}
	count, err := s.store.CountNamedPosts(q.Context(), u.ID)
	if err != nil {
		return err
	}
	posts, err := s.store.NamedPosts(q.Context(), u.ID, 20)
	if err != nil {
		return err
	}
	views, err := q.viewPosts(0, posts...)
	if err != nil {
		return err
	}
	return q.render(http.StatusOK, "profile", u.Name, struct {
		U      userView
		Bio    template.HTML
		Joined time.Time
		Count  int
		Posts  []postView
	}{q.viewUser(u), markup.Render(u.Bio, func(int64) markup.Quote { return markup.Quote{} }), u.CreatedAt, count, views})
}

func (s *Server) file(q *request) error {
	key := q.PathValue("key")
	if len(key) != 32 {
		return errNotFound
	}
	thumb := q.URL.Query().Has("thumb")
	f, mime, err := s.store.OpenFile(q.Context(), key, thumb)
	if errors.Is(err, store.ErrNoThumb) {
		http.ServeFileFS(q.w, q.Request, assets, "static/video.svg")
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	if strings.HasPrefix(mime, "video/") {
		if err := http.NewResponseController(q.w).SetWriteDeadline(time.Now().Add(transferTime)); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return err
		}
	}
	h := q.w.Header()
	h.Set("Content-Type", mime)
	// Revalidated every time, so a file is not shown after logging out.
	h.Set("Cache-Control", "private, no-cache")
	h.Set("ETag", `"`+key+map[bool]string{true: "-t"}[thumb]+`"`)
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	http.ServeContent(q.w, q.Request, "", time.Time{}, f)
	return nil
}
