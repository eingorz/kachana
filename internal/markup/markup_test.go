package markup

import (
	"slices"
	"testing"
)

func TestRender(t *testing.T) {
	resolve := func(id int64) Quote {
		if id == 5 {
			return Quote{Href: "#p5", Label: "(OP)"}
		}
		return Quote{}
	}
	for in, want := range map[string]string{
		"a\nb":                     "a<br>b",
		`<b> & "x"`:                "&lt;b&gt; &amp; &#34;x&#34;",
		">zelená <i>":              `<span class="green">&gt;zelená &lt;i&gt;</span>`,
		">>5 ahoj":                 `<a class="quote" data-post="5" href="#p5">&gt;&gt;5 (OP)</a> ahoj`,
		">>6":                      `<span class="quote dead">&gt;&gt;6</span>`,
		"javascript:alert(1)":      "javascript:alert(1)",
		"(http://x.cz/a?b=1&c=2).": `(<a href="http://x.cz/a?b=1&amp;c=2" target="_blank" rel="noopener noreferrer nofollow">http://x.cz/a?b=1&amp;c=2</a>).`,
		`http://x.cz/"onclick=1`:   `<a href="http://x.cz/" target="_blank" rel="noopener noreferrer nofollow">http://x.cz/</a>&#34;onclick=1`,
	} {
		if got := string(Render(in, resolve)); got != want {
			t.Errorf("%q\n got %s\nwant %s", in, got, want)
		}
	}
	if got := Refs(">>1 >>2\n>>1 >3 >>0"); !slices.Equal(got, []int64{1, 2}) {
		t.Error(got)
	}
}
