package web

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/eingorz/kachana/internal/i18n"
	"github.com/eingorz/kachana/internal/store"
)

func TestScale(t *testing.T) {
	t.Parallel()
	for most, want := range map[float64]string{0: "1 1", 1: "1 1", 3: "3 1", 5: "6 2", 14: "15 5", 54: "60 20", 100: "100 50", 101: "150 50", 999: "1000 500", 123456: "150000 50000", .3: "1 1"} {
		top, step := scale(most)
		if got := fmt.Sprintf("%.0f %.0f", top, step); got != want {
			t.Errorf("%v: %s, want %s", most, got, want)
		}
		if top < most || top/step > 4 {
			t.Errorf("%v does not fit under %v", most, top)
		}
	}
	for n, want := range map[float64]string{7: "7", 1500: "1\u00a0500", 50000: "50\u00a0000", 2500000: "2.5 M"} {
		if got := grouped(n); got != want {
			t.Errorf("%v: %q", n, got)
		}
	}
}

// drawn reads the columns of the chart after a heading: the highest value on the
// axis, and for each column its words and the heights of its bars in percent.
func drawn(t *testing.T, body, title string) (top float64, tips []string, bars [][]float64) {
	t.Helper()
	_, rest, ok := strings.Cut(body, "<h2>"+title+"</h2>")
	if !ok {
		t.Fatalf("no chart %q", title)
	}
	rest, _, _ = strings.Cut(rest, "</section>")
	for _, m := range regexp.MustCompile(`<text x="100%" y="0.00%" dy="4">(\d+)`).FindAllStringSubmatch(rest, -1) {
		top, _ = strconv.ParseFloat(m[1], 64)
	}
	for _, g := range regexp.MustCompile(`(?s)<g class="col"[^>]*aria-label="([^"]*)">(.*?)</g>`).FindAllStringSubmatch(rest, -1) {
		tips = append(tips, g[1])
		var hs []float64
		for _, b := range regexp.MustCompile(`class="(?:first|second)" x="[\d.]+%" width="[\d.]+%" y="([\d.]+)%" height="([\d.]+)%"`).FindAllStringSubmatch(g[2], -1) {
			y, _ := strconv.ParseFloat(b[1], 64)
			h, _ := strconv.ParseFloat(b[2], 64)
			if math.Abs(y+h-100) > .02 {
				t.Errorf("%s: a bar does not stand on the axis: %v + %v", g[1], y, h)
			}
			hs = append(hs, h)
		}
		bars = append(bars, hs)
	}
	return
}

func TestChartsMatchNumbers(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.setClock(time.Date(2026, 6, 8, 9, 0, 0, 0, time.Local))
	admin := e.setup()
	admin.board("b", "50")
	a, mod := admin.member("TAJNYAUTOR", store.RoleUser), admin.member("moda", store.RoleMod)
	for day, n := range []int{7, 0, 1, 3, 0, 12, 2} {
		e.setClock(time.Date(2026, 6, 8+day, 9+day, 30, 0, 0, time.Local))
		for _, c := range []*client{a, mod, admin} {
			c.login()
		}
		if n == 0 {
			continue
		}
		op := a.thread("b", "body", "x", "as", "anon")
		for range n - 1 {
			a.reply(op, "body", "x", "as", "anon")
		}
	}
	body := mod.must(mod.get("/mod/stats?period=7"), 200).body
	top, tips, bars := drawn(t, body, "Posty a thready v čase")
	if top != 15 || len(bars) != 7 || tips[0] != "8. 6.: 7 postů, 1 thread" || tips[1] != "9. 6.: 0 postů, 0 threadů" {
		t.Fatal(top, tips)
	}
	sums := []float64{0, 0}
	for i, hs := range bars {
		for k := range hs {
			sums[k] += math.Round(hs[k] * top / 100)
		}
		if want := 100 * []float64{7, 0, 1, 3, 0, 12, 2}[i] / 15; math.Abs(hs[0]-want) > .02 {
			t.Errorf("%s is %v %% high, want %v", tips[i], hs[0], want)
		}
	}
	all := facts(body)
	if fmt.Sprint(sums[0]) != all["Posty"] || fmt.Sprint(sums[1]) != all["Thready"] || all["Posty"] != "25" {
		t.Errorf("the columns add up to %v, the summary says %v", sums, all)
	}
	for title, n := range map[string]int{"Podle hodin": 24, "Podle dnů v týdnu": 7} {
		top, tips, bars := drawn(t, body, title)
		sum := 0.0
		for _, hs := range bars {
			sum += math.Round(hs[0] * top / 100)
		}
		if len(tips) != n || sum != 25 {
			t.Errorf("%s: %d columns with %v posts", title, len(tips), sum)
		}
	}
	// No list of days or hours to be seen: each table of a chart is for readers only.
	for _, title := range []string{"Posty a thready v čase", "Podle hodin", "Podle dnů v týdnu"} {
		_, rest, _ := strings.Cut(body, "<h2>"+title+"</h2>")
		before, _, _ := strings.Cut(rest, "<table")
		if !strings.HasSuffix(before, `<div class="sr">`) {
			t.Errorf("%s has a table in sight", title)
		}
	}
	_, main, _ := strings.Cut(body, "<main")
	main, _, _ = strings.Cut(main, "</main>")
	lacks(t, main, "TAJNYAUTOR", "nonym", "Přírůstek", "%)")
	if strings.Contains(main, "style=") {
		t.Error("the policy forbids inline styles")
	}
	full := admin.get("/mod/stats?period=7").body
	if _, tips, bars := drawn(t, full, "Přírůstek souborů"); len(bars) != 7 || !strings.HasSuffix(tips[0], " kB") || !strings.HasSuffix(tips[1], ": 0") || bars[1][0] != 0 {
		t.Error(tips, bars)
	}

	// Longer periods say what a column stands for.
	for period, by := range map[string]string{"30": "po dnech", "365": "po měsících", "all": "po dnech"} {
		contains(t, mod.get("/mod/stats?period="+period).body, "<span>"+by+"</span>")
	}
	e.setClock(e.clock.AddDate(0, 0, 60))
	mod.login()
	contains(t, mod.get("/mod/stats?period=all").body, "<span>po týdnech", "8. 6.: 25 postů")
}

func TestTimelineUnits(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 6, 17, 12, 0, 0, 0, time.Local)
	for days, want := range map[int]string{0: "day 1", 20: "day 21", 40: "week 7", 300: "month 11", 1000: "month 34", 4000: "year 12"} {
		l := newTimeline("cs", "all", now.AddDate(0, 0, -days), now)
		rows := l.rows(now, 0, nil, nil)
		if got := fmt.Sprintf("%s %d", l.unit, len(rows)); got != want {
			t.Errorf("%d days: %s, want %s", days, got, want)
		}
		for _, lang := range i18n.Langs {
			if key := "stats.by_" + l.unit; i18n.T(lang, key) == key {
				t.Errorf("%s is missing in %s", key, lang)
			}
		}
	}
}
