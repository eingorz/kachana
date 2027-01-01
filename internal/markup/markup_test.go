package markup

import (
	"slices"
	"strings"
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
		"  >odsazená":              `<span class="green">  &gt;odsazená</span>`,
		"  >>5":                    `  <a class="quote" data-post="5" href="#p5">&gt;&gt;5 (OP)</a>`,
		"a > b":                    "a &gt; b",
		"@pepa":                    "@pepa",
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

func TestEmotes(t *testing.T) {
	r := Resolver{Emote: func(name string) string { return map[string]string{"kachna": "/file/k"}[name] }}
	const img = `<img class="emote" src="/file/k" alt=":kachna:" title=":kachna:">`
	for in, want := range map[string]string{
		"a :kachna::Kachna: b":     "a " + img + img + " b",
		":neni: 10:20:30 :kachna":  ":neni: 10:20:30 :kachna",
		"http://x.cz/:kachna: ano": `<a href="http://x.cz/:kachna" target="_blank" rel="noopener noreferrer nofollow">http://x.cz/:kachna</a>: ano`,
	} {
		if got := string(r.Render(in)); got != want {
			t.Errorf("%q\n got %s\nwant %s", in, got, want)
		}
	}
}

func TestMentions(t *testing.T) {
	r := Resolver{User: func(name string) string {
		return map[string]string{"pepa": "Pepa", "jan.": "Jan.", "jan": "jan", "řízek": "Řízek"}[strings.ToLower(name)]
	}}
	const pepa = `<a class="mention" href="/u/Pepa">@Pepa</a>`
	for in, want := range map[string]string{
		"@pepa @PEPA, (@pepa).":     pepa + " " + pepa + ", (" + pepa + ").",
		">citace @pepa":             `<span class="green">&gt;citace ` + pepa + `</span>`,
		"@jan. a @nikdo":            `<a class="mention" href="/u/Jan.">@Jan.</a> a @nikdo`,
		"@řízek":                    `<a class="mention" href="/u/%C5%98%C3%ADzek">@Řízek</a>`,
		"mail@example.com x@pepa":   "mail@example.com x@pepa",
		"http://x.cz/?a=,@pepa ano": `<a href="http://x.cz/?a=,@pepa" target="_blank" rel="noopener noreferrer nofollow">http://x.cz/?a=,@pepa</a> ano`,
	} {
		if got := string(r.Render(in)); got != want {
			t.Errorf("%q\n got %s\nwant %s", in, got, want)
		}
	}
	if got := Mentions("http://x.cz/?a=,@pepa ,@jana"); !slices.Equal(got, []string{"jana"}) {
		t.Error("a link counts as a mention:", got)
	}
}

func TestPreview(t *testing.T) {
	for in, want := range map[string]string{
		"a  b\n\n>c <i>\nd":       `a b<br><span class="green">&gt;c &lt;i&gt;</span><br>d`,
		"text >ne":                `text &gt;ne`,
		">>12 ne":                 `&gt;&gt;12 ne`,
		" \n ":                    "",
		"12345\n>6789 abc\nkonec": `12345<br><span class="green">&gt;6789 a…</span>`,
	} {
		if got := string(Preview(in, 12)); got != want {
			t.Errorf("%q: %s", in, got)
		}
	}
}
