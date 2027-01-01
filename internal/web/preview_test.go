package web

import (
	"strings"
	"testing"
)

func TestPreviewOnMainPage(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.setup()
	admin.board("b", "10")
	titled := admin.thread("b", "subject", ">zelený název", "body", "první\n>zelená <b>")
	admin.reply(titled, "body", ">>"+titled+"\n>citace\nodpověď")
	plain := admin.thread("b", "body", ">bez názvu")
	page := admin.must(admin.get("/"), 200).body
	preview := func(id string) string {
		_, rest, _ := strings.Cut(page, `id="preview`+id+`"`)
		rest, _, _ = strings.Cut(rest, "</div>")
		return rest
	}
	contains(t, preview(titled), `<h3><span class="green">&gt;zelený název</span></h3>`, `<p>první<br><span class="green">&gt;zelená &lt;b&gt;</span></p>`,
		`</b> <span class="green">&gt;citace</span><br>odpověď</p>`)
	contains(t, preview(plain), `<h3><span class="green">&gt;bez názvu</span></h3>`)
}
