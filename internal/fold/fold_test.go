package fold

import (
	"strings"
	"testing"
)

func TestString(t *testing.T) {
	for in, want := range map[string]string{
		"Příliš ŽLUŤOUČKÝ kůň": "prilis zlutoucky kun",
		"r\u030Ci\u0301zek":    "rizek", // the same letters written with combining marks
		"Łódź, straße":         "lodz, strase",
		"Ёлка 42 >>7":          "ёлка 42 >>7",
	} {
		if got := String(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestAround(t *testing.T) {
	long := strings.Repeat("nudná vata ", 30) + "schovaný ŘÍZEK " + strings.Repeat("další vata ", 30)
	got := Around(long, []string{"rizek"}, 60)
	if !strings.Contains(got, "ŘÍZEK") || !strings.HasPrefix(got, "…") || !strings.HasSuffix(got, "…") || len([]rune(got)) > 62 {
		t.Errorf("%q", got)
	}
	if got := Around("krátký\ntext", []string{"nic"}, 60); got != "krátký text" {
		t.Errorf("%q", got)
	}
	if got := Around(long, nil, 20); !strings.HasPrefix(got, "nudná") {
		t.Errorf("%q", got)
	}
}
