package push

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/eingorz/kachana/internal/markup"
)

type Kind string

const (
	Reply   Kind = "reply"
	Mention Kind = "mention"
	Thread  Kind = "thread"
	test    Kind = "test"
)

// Event is one new post. AuthorID is only used to skip the author's own
// devices and never gets into a message.
type Event struct {
	PostID   int64
	ThreadID int64 // equal to PostID when the post opens a thread
	Board    string
	Subject  string
	Body     string
	HasFile  bool
	Quoted   []int64 // numbers after >> in Body, see markup.Refs

	AuthorID   int64
	AuthorName string // ignored when AnonNumber is set
	AnonNumber int    // not 0 = anonymous, the number shown in the thread
}

// message is everything the service worker learns about a notification.
type message struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	URL   string `json:"url"`
	Tag   string `json:"tag"`
	Icon  string `json:"icon"`
	Badge string `json:"badge"`
}

func newMessage(e Event, k Kind, in Instance, lang string) message {
	id := strconv.FormatInt(e.PostID, 10)
	m := message{
		Title: in.Name + ": " + text(lang, "title."+string(k)),
		URL:   "/t/" + strconv.FormatInt(e.ThreadID, 10) + "#p" + id,
		Tag:   "p" + id,
		Icon:  in.icon(),
		Badge: assetURL("badge-96.png"),
	}
	if k == test {
		m.Body, m.URL, m.Tag = text(lang, "test.body"), "/settings", "test"
		return m
	}
	if e.Board != "" {
		m.Title += " · /" + e.Board + "/"
	}
	author := e.AuthorName
	if e.AnonNumber != 0 {
		author = fmt.Sprintf("%s %d", in.AnonName, e.AnonNumber)
	}
	var parts []string
	if k == Thread && e.Subject != "" {
		parts = append(parts, shorten(e.Subject, 100))
	}
	if s := shorten(quotes.ReplaceAllString(e.Body, " "), 160); s != "" {
		parts = append(parts, s)
	} else if e.HasFile {
		parts = append(parts, text(lang, "attachment"))
	}
	m.Body = strings.Join(parts, " – ")
	if author != "" {
		m.Body = strings.TrimSuffix(author+": "+m.Body, ": ")
	}
	return m
}

func (m message) encode() ([]byte, error) { return json.Marshal(m) }

var quotes = regexp.MustCompile(`>>\d+`)

func shorten(s string, max int) string {
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) <= max {
		return string(r)
	}
	return strings.TrimSpace(string(r[:max])) + "…"
}

// Mentions lists the lower-case names after @ in body.
func Mentions(body string) []string { return markup.Mentions(body) }
