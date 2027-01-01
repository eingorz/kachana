package web

import (
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/eingorz/kachana/internal/store"
)

const statRows = 10 // of the longest lists

// periods are the choices of ?period=, the first one is the default.
var periods = []string{"30", "7", "365", "all"}

// statRow is a line of a table: exact numbers and strokes for the eye.
type statRow struct {
	Label          string
	Posts, Threads int
	Bytes          int64
	Strokes        int
}

// statTable is the value of the template "stat-rows".
type statTable struct {
	Rows    []statRow
	Threads bool // has a column for them
}

type statThread struct {
	ID           int64
	Title, Board string
	Posts        int
	Strokes      int
}

type statReaction struct {
	store.ReactionStat
	Strokes int
}

type statPerson struct {
	store.PersonStat
	Strokes int
}

type statsData struct {
	*store.Stats
	Period                    string
	Periods                   []string
	Zone                      string
	Time, Boards, Hours, Days []statRow
	Live                      []statThread
	Used                      []statReaction
	People                    []statPerson // only for an admin
	Files                     []statRow    // only for an admin
	AnonShare                 string       // only for an admin
}

// strokes scales n to at most 24 strokes; anything above zero gets one.
func strokes(n, most int64) int {
	if n <= 0 || most <= 0 {
		return 0
	}
	return max(1, int(math.Round(24*float64(n)/float64(most))))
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

// timeline divides the time from a moment until now: short periods into days,
// longer ones into months and the longest into years. Empty rows stay.
type timeline struct {
	next  func(time.Time) time.Time
	start time.Time
	label string
}

func newTimeline(lang, period string, from, now time.Time) timeline {
	day := "2 Jan"
	if lang == "cs" {
		day = "2. 1."
	}
	switch {
	case period == "7" || period == "30":
		return timeline{func(t time.Time) time.Time { return t.AddDate(0, 0, 1) }, startOfDay(from), day}
	case now.Sub(from) < 2*366*24*time.Hour:
		return timeline{func(t time.Time) time.Time { return t.AddDate(0, 1, 0) }, time.Date(from.Year(), from.Month(), 1, 0, 0, 0, 0, from.Location()), "1/2006"}
	}
	return timeline{func(t time.Time) time.Time { return t.AddDate(1, 0, 0) }, time.Date(from.Year(), 1, 1, 0, 0, 0, 0, from.Location()), "2006"}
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

func measure(rows []statRow, value func(statRow) int64) {
	most := int64(0)
	for _, r := range rows {
		most = max(most, value(r))
	}
	for i := range rows {
		rows[i].Strokes = strokes(value(rows[i]), most)
	}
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
	posts := func(r statRow) int64 { return int64(r.Posts) }

	line := newTimeline(q.lang, d.Period, from, now)
	d.Time = line.rows(now, len(d.Slots), func(i int) time.Time { return d.Slots[i].At }, func(r *statRow, i int) {
		r.Posts, r.Threads = r.Posts+d.Slots[i].Posts, r.Threads+d.Slots[i].Threads
	})
	measure(d.Time, posts)
	d.Hours, d.Days = make([]statRow, 24), make([]statRow, 7)
	for i := range d.Hours {
		d.Hours[i].Label = fmt.Sprintf("%d:00", i)
	}
	for i, name := range strings.Split(q.T("stats.weekdays"), "|")[:7] {
		d.Days[i].Label = name
	}
	for _, x := range d.Slots {
		at := x.At.In(now.Location())
		d.Hours[at.Hour()].Posts += x.Posts
		d.Days[(int(at.Weekday())+6)%7].Posts += x.Posts
	}
	measure(d.Hours, posts)
	measure(d.Days, posts)
	for _, b := range d.Stats.Boards {
		d.Boards = append(d.Boards, statRow{Label: "/" + b.Slug + "/ " + b.Name, Posts: b.Posts, Threads: b.Threads})
	}
	measure(d.Boards, posts)
	for _, x := range d.Stats.Live {
		t, err := s.store.Thread(q.Context(), x.ID)
		if err != nil {
			return err
		}
		d.Live = append(d.Live, statThread{t.ID, threadTitle(q, t), t.BoardSlug, x.Posts, strokes(int64(x.Posts), int64(d.Stats.Live[0].Posts))})
	}
	for _, r := range d.Reactions {
		d.Used = append(d.Used, statReaction{r, strokes(int64(r.Count), int64(d.Reactions[0].Count))})
	}
	if a := d.Admin; a != nil {
		for _, p := range a.People {
			d.People = append(d.People, statPerson{p, strokes(int64(p.Posts), int64(a.People[0].Posts))})
		}
		d.Files = line.rows(now, len(a.Files), func(i int) time.Time { return a.Files[i].At }, func(r *statRow, i int) { r.Bytes += a.Files[i].Bytes })
		measure(d.Files, func(r statRow) int64 { return r.Bytes })
		d.AnonShare = "0 %"
		if d.Posts > 0 {
			d.AnonShare = fmt.Sprintf("%.0f %%", 100*float64(a.Anon)/float64(d.Posts))
		}
	}
	return q.render(http.StatusOK, "stats", q.T("stats.title"), d)
}
