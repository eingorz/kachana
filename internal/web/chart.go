package web

import (
	"math"
	"strconv"
	"strings"
)

// A chart is drawn on the server as SVG. All positions are parts of the whole in
// percent, so it fits any width without scripts and without inline styles.
type chart struct {
	By    string // what one column stands for
	Ticks []chartTick
	Cols  []chartCol
	Two   bool // has the second series, threads
	Table statTable
	Small bool
}

type chartTick struct {
	Label string
	Y     float64 // from the top
}

type chartCol struct {
	X, W, Mid float64
	Tip       string // the exact values
	Bars      []chartBar
	Axis      string // a label under the chart, only for some
	Wide      bool   // the label is left out on a phone
}

type chartBar struct {
	Second  bool
	X, W, H float64
}

func (b chartBar) Y() float64 { return 100 - b.H }

// scale picks the top of the axis and its step: 1, 2 or 5 times a power of ten,
// at most four steps and never less than one.
func scale(most float64) (top, step float64) {
	if most <= 0 {
		return 1, 1
	}
	step = math.Pow(10, math.Floor(math.Log10(most)))
	for _, f := range []float64{.1, .2, .5, 1, 2, 5} {
		if s := step * f; s >= 1 && math.Ceil(most/s) <= 4 {
			step = s
			break
		}
	}
	step = max(1, step)
	return math.Ceil(most/step) * step, step
}

// grouped writes a number in groups of three, a very large one in millions.
func grouped(n float64) string {
	if n >= 1e6 {
		return strconv.FormatFloat(math.Round(n/1e5)/10, 'f', -1, 64) + " M"
	}
	s := strconv.FormatFloat(n, 'f', 0, 64)
	if len(s) > 3 {
		s = s[:len(s)-3] + "\u00a0" + s[len(s)-3:]
	}
	return s
}

// newChart draws rows. The values are posts and threads, or only sizes.
func (q *request) newChart(t statTable, by string, axis func(i int, r statRow) string, every int) chart {
	c := chart{By: by, Two: t.Threads, Table: t}
	p := page{request: q}
	unit, name := 1.0, ""
	most := 0.0
	for _, r := range t.Rows {
		most = max(most, float64(r.Posts), float64(r.Threads), float64(r.Bytes))
	}
	if t.Bytes {
		for _, u := range []string{" kB", " MB", " GB", " TB"} {
			if unit, name = unit*1024, u; most < 1024*unit {
				break
			}
		}
	}
	top, step := scale(most / unit)
	for v := 0.0; v <= top+step/2; v += step {
		c.Ticks = append(c.Ticks, chartTick{grouped(v) + name, 100 - 100*v/top})
	}
	height := func(v float64) float64 {
		if v <= 0 {
			return 0
		}
		return max(.8, 100*v/unit/top) // something has to be seen
	}
	w := 100 / float64(max(1, len(t.Rows)))
	gap := .14
	if len(t.Rows) > 40 {
		gap = .08
	}
	for i, r := range t.Rows {
		x := float64(i) * w
		col := chartCol{X: x, W: w, Mid: x + w/2}
		var values []string
		switch {
		case t.Bytes:
			col.Bars = []chartBar{{X: x + w*gap, W: w * (1 - 2*gap), H: height(float64(r.Bytes))}}
			values = []string{"0"}
			if r.Bytes > 0 {
				values[0] = size(r.Bytes)
			}
		case t.Threads:
			one := w * (1 - 2*gap)
			col.Bars = []chartBar{{X: x + w*gap, W: one * .66, H: height(float64(r.Posts))},
				{Second: true, X: x + w*gap + one*.7, W: one * .3, H: height(float64(r.Threads))}}
			values = []string{p.N("count.posts", r.Posts), p.N("count.threads", r.Threads)}
		default:
			col.Bars = []chartBar{{X: x + w*gap, W: w * (1 - 2*gap), H: height(float64(r.Posts))}}
			values = []string{p.N("count.posts", r.Posts)}
		}
		col.Tip = r.Label + ": " + strings.Join(values, ", ")
		if i%every == 0 {
			col.Axis = axis(i, r)
			col.Wide = i/every%2 == 1
		}
		c.Cols = append(c.Cols, col)
	}
	return c
}

// size is a number of bytes for people.
func size(n int64) string {
	switch {
	case n < 1<<20:
		return strconv.FormatInt(max(1, n>>10), 10) + " kB"
	case n < 1<<30:
		return strconv.FormatFloat(float64(n)/(1<<20), 'f', 1, 64) + " MB"
	}
	return strconv.FormatFloat(float64(n)/(1<<30), 'f', 1, 64) + " GB"
}
