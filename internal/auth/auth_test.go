package auth

import (
	"fmt"
	"testing"
	"time"
)

func TestLimiterSweepsOnceAMinute(t *testing.T) {
	now := time.Unix(1e9, 0)
	l := NewLimiter(time.Second, func() time.Time { return now })
	fill := func(name string) {
		for i := range 10_001 {
			l.Take(fmt.Sprint(name, i), 1)
		}
	}
	fill("a")
	now = now.Add(time.Hour)
	l.Take("x", 1) // everything before is over
	if len(l.hits) != 1 {
		t.Fatalf("%d left", len(l.hits))
	}
	fill("b")
	now = now.Add(30 * time.Second)
	l.Take("y", 1)
	if len(l.hits) < 10_000 {
		t.Error("walked through everything again within a minute")
	}
	if !l.Take("b1", 1) {
		t.Error("an old counter still counts")
	}
	now = now.Add(31 * time.Second)
	l.Take("z", 1)
	if len(l.hits) > 2 {
		t.Errorf("%d left", len(l.hits))
	}
}

func TestLimiter(t *testing.T) {
	now := time.Unix(1e9, 0)
	l := NewLimiter(time.Minute, func() time.Time { return now })
	if !l.Take("k", 2) || !l.Take("k", 2) || l.Take("k", 2) {
		t.Error("wrong count")
	}
	l.Release("k")
	l.Release("k")
	if !l.Take("k", 2) {
		t.Error("released attempts count")
	}
}
