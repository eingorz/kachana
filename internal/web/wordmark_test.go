package web

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestWordmarkFits(t *testing.T) {
	t.Parallel()
	size := regexp.MustCompile(`width="(\d+)" height="(\d+)"`)
	for _, name := range []string{"Kachana", "K", "Žluťoučký kůň", "Parta z hospody U Zlatého řízku", strings.Repeat("W", 40),
		strings.Repeat("Ů ", 19) + "Ů", "Вася", "<b>&"} {
		svg := string(wordmark(name))
		m := size.FindStringSubmatch(svg)
		if m == nil {
			t.Fatalf("%s: %s", name, svg)
		}
		w, _ := strconv.Atoi(m[1])
		h, _ := strconv.Atoi(m[2])
		if w > 861 || h > 232 || w < 10 {
			t.Errorf("%s: %d×%d", name, w, h)
		}
		if strings.Contains(svg, "<b>") {
			t.Error("name is not escaped")
		}
	}
	if n := strings.Count(string(wordmark("Parta z hospody U Zlatého řízku")), "<text"); n < 2 {
		t.Errorf("a long name is on %d line", n)
	}
	if n := strings.Count(string(wordmark("Kachana")), "<text"); n != 1 {
		t.Errorf("a short name is on %d lines", n)
	}
}

func TestTicks(t *testing.T) {
	t.Parallel()
	for n, want := range map[int]int{0: 0, 1: 1, 27: 10, 1000: 18} {
		if got := strings.Count(string(ticks(n)), "v9"); got != want {
			t.Errorf("%d: %d lines, want %d", n, got, want)
		}
	}
}

func TestCaronsGetRoom(t *testing.T) {
	t.Parallel()
	if got := spaced("Žluť <ťo ď"); got != `Žluť &lt;ť<tspan dx="16">o</tspan> ď` {
		t.Error(got)
	}
	if wordWidth("ťo") != wordWidth("to")+caronSpace {
		t.Error("the room is not counted")
	}
}
