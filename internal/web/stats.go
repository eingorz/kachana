package web

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/eingorz/kachana/internal/store"
)

const statRows = 10 // of the longest lists

// periods are the choices of ?period=, the first one is the default.
var periods = []string{"30", "7", "365", "all"}

// statRow is a column of a chart or a line of a table.
type statRow struct {
	Label          string
	Posts, Threads int
	Bytes          int64
	Share          float64 // of the longest line, in percent
}

// statTable holds the numbers of a chart, also for people who cannot see it.
type statTable struct {
	Rows    []statRow
	Threads bool // posts and threads
	Bytes   bool // sizes instead of posts
}

type statThread struct {
	ID           int64
	Title, Board string
	Posts        int
	Share        float64
}

type statReaction struct {
	store.ReactionStat
	Share float64
}

type statPerson struct {
	store.PersonStat
	Share float64
}

type statsData struct {
	*store.Stats
	Period            string
	Periods           []string
	Zone              string
	Time, Hours, Days chart
	Boards            []statRow
	Live              []statThread
	Used              []statReaction
	People            []statPerson // only for an admin
	Files             chart        // only for an admin
	AnonShare         string       // only for an admin
}

func share(n, most int) float64 {
	if most <= 0 {
		return 0
	}
	return 100 * float64(n) / float64(most)
}

func startOfDay(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

// since is the first moment of a period: midnight so many calendar days ago,
// today included. Zero means from the beginning.
func since(period string, now time.Time) time.Time {
	days := map[string]int{"7": 7, "30": 30, "365": 365}[period]
	if days == 0 {
		return time.Time{}
	}
	return startOfDay(now).AddDate(0, 0, 1-days)
}

// timeline divides the time from a moment until now into days, weeks, months or
// years, so that the columns stay readable. Empty ones stay.
type timeline struct {
	unit  string
	next  func(time.Time) time.Time
	start time.Time
	label string
}

func newTimeline(lang, period string, from, now time.Time) timeline {
	day := "2 Jan"
	if lang == "cs" {
		day = "2. 1."
	}
	age := now.Sub(from)
	switch {
	case period == "7" || period == "30" || period == "all" && age < 31*24*time.Hour:
		return timeline{"day", func(t time.Time) time.Time { return t.AddDate(0, 0, 1) }, startOfDay(from), day}
	case period == "all" && age < 26*7*24*time.Hour:
		monday := startOfDay(from).AddDate(0, 0, -(int(from.Weekday())+6)%7)
		return timeline{"week", func(t time.Time) time.Time { return t.AddDate(0, 0, 7) }, monday, day}
	case age < 5*365*24*time.Hour:
		return timeline{"month", func(t time.Time) time.Time { return t.AddDate(0, 1, 0) }, time.Date(from.Year(), from.Month(), 1, 0, 0, 0, 0, from.Location()), "1/2006"}
	}
	return timeline{"year", func(t time.Time) time.Time { return t.AddDate(1, 0, 0) }, time.Date(from.Year(), 1, 1, 0, 0, 0, 0, from.Location()), "2006"}
}

// rows sorts values, which come in order of time, into the rows.
func (l timeline) rows(now time.Time, n int, at func(int) time.Time, add func(*statRow, int)) []statRow {
	var out []statRow
	i := 0
	for t := l.start; !t.After(now); t = l.next(t) {
		r := statRow{Label: t.Format(l.label)}
		for end := l.next(t); i < n && at(i).Before(end); i++ {
			add(&r, i)
		}
		out = append(out, r)
	}
	return out
}

func (s *Server) stats(q *request) error {
	d := statsData{Period: periods[0], Periods: []string{"7", "30", "365", "all"}}
	if p := q.URL.Query().Get("period"); oneOf(p, periods...) {
		d.Period = p
	}
	now := s.store.Now().Local()
	from := since(d.Period, now)
	var err error
	// What is connected with people does not even leave the database.
	if d.Stats, err = s.store.Stats(q.Context(), from, statRows, q.user.IsAdmin()); err != nil {
		return err
	}
	d.Zone = now.Format("MST, UTC-07:00")
	if from.IsZero() {
		if from = now; !d.First.IsZero() {
			from = d.First.In(now.Location())
		}
	}

	line := newTimeline(q.lang, d.Period, from, now)
	unit := "stats.by_" + line.unit
	by := q.T(unit)
	label := func(_ int, r statRow) string { return r.Label }
	rows := line.rows(now, len(d.Slots), func(i int) time.Time { return d.Slots[i].At }, func(r *statRow, i int) {
		r.Posts, r.Threads = r.Posts+d.Slots[i].Posts, r.Threads+d.Slots[i].Threads
	})
	every := (len(rows) + 7) / 8 // about eight labels, half of them on a phone
	d.Time = q.newChart(statTable{Rows: rows, Threads: true}, by, label, every)

	hours, days := make([]statRow, 24), make([]statRow, 7)
	for i := range hours {
		hours[i].Label = fmt.Sprintf("%d:00", i)
	}
	for i, name := range strings.Split(q.T("stats.weekdays"), "|")[:7] {
		days[i].Label = name
	}
	for _, x := range d.Slots {
		at := x.At.In(now.Location())
		hours[at.Hour()].Posts += x.Posts
		days[(int(at.Weekday())+6)%7].Posts += x.Posts
	}
	d.Hours = q.newChart(statTable{Rows: hours}, "", label, 4)
	d.Days = q.newChart(statTable{Rows: days}, "", func(_ int, r statRow) string { return string([]rune(r.Label)[:2]) }, 1)
	for i := range d.Days.Cols {
		d.Days.Cols[i].Wide = false // short enough for a phone
	}
	d.Hours.Small, d.Days.Small = true, true

	for _, b := range d.Stats.Boards[:min(len(d.Stats.Boards), statRows)] { // the busiest come first
		d.Boards = append(d.Boards, statRow{Label: "/" + b.Slug + "/ " + b.Name, Posts: b.Posts, Threads: b.Threads, Share: share(b.Posts, d.Stats.Boards[0].Posts)})
	}
	for _, x := range d.Stats.Live {
		t, err := s.store.Thread(q.Context(), x.ID)
		if err != nil {
			return err
		}
		d.Live = append(d.Live, statThread{t.ID, threadTitle(q, t), t.BoardSlug, x.Posts, share(x.Posts, d.Stats.Live[0].Posts)})
	}
	for _, r := range d.Reactions {
		d.Used = append(d.Used, statReaction{r, share(r.Count, d.Reactions[0].Count)})
	}
	if a := d.Admin; a != nil {
		for _, p := range a.People {
			d.People = append(d.People, statPerson{p, share(p.Posts, a.People[0].Posts)})
		}
		sizes := line.rows(now, len(a.Files), func(i int) time.Time { return a.Files[i].At }, func(r *statRow, i int) { r.Bytes += a.Files[i].Bytes })
		d.Files = q.newChart(statTable{Rows: sizes, Bytes: true}, by, label, every)
		d.AnonShare = "0 %"
		if d.Posts > 0 {
			d.AnonShare = fmt.Sprintf("%.0f %%", 100*float64(a.Anon)/float64(d.Posts))
		}
	}
	return q.render(http.StatusOK, "stats", q.T("stats.title"), d)
}
