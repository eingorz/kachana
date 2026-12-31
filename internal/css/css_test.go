package css

import (
	"errors"
	"strings"
	"testing"
)

func TestAccepted(t *testing.T) {
	for _, s := range []string{
		"",
		":root { --accent: #f0f; } .top::before { content: \"Vítej: // tady\"; }",
		"a { background: url(/brand/logo) } b { background: url( \"/brand/mascot?v=1\" ) } svg { fill: url(#x) }",
		"@media (max-width: 760px) { .top { width: calc(100% - (2 * 4px)); } }",
		"@font-face { font-family: X; src: local(\"Arial\"), url('/static/Syne.woff2') format('woff2'); }",
		"/* https://example.com/ @import */ a[href^=\"/b/\"] { color: red }",
		"a { background: image-set(\"/a.png\" type(\"image/png\") 1x) } .a\\:b { x: y }",
	} {
		if _, err := Check(s); err != nil {
			t.Errorf("%s\n%v", s, err)
		}
	}
	if s, err := Check("a{}\r\nb{}\r"); err != nil || s != "a{}\nb{}\n" {
		t.Errorf("%q %v", s, err)
	}
}

func TestRefused(t *testing.T) {
	for s, want := range map[string]Reason{
		"a { background: url(https://evil.test/x.png) }":                Foreign,
		"a { background: url( 'HTTPS://evil.test/x.png' ) }":            Foreign,
		"a { background: url(//evil.test/x) }":                          Foreign,
		"a { background: url(/\\\\evil.test/x) }":                       Foreign,
		"a { background: url(\\/\\/evil.test/x) }":                      Foreign,
		"a { background: url(\"/\\9/evil.test\") }":                     Foreign,
		"a { background: u\\72l(https://evil.test/) }":                  Foreign,
		"a { background: \\000075rl(\"\\68ttps://evil.test/\") }":       Foreign,
		"a { background: URL(data:image/svg+xml,x) }":                   Foreign,
		"a { background: url(x.png) }":                                  Foreign,
		"a { background: image-set(\"https://evil.test/x\" 1x) }":       Foreign,
		"a { background: -webkit-image-set(url(http://evil.test) 1x)}":  Foreign,
		":root { --x: \"https://evil.test/x\" } a { b: src(var(--x)) }": Foreign,
		":root { --x: \" //evil.test/x\" }":                             Foreign,
		"@font-face { src: url(https://evil.test/f.woff2) }":            Foreign,
		"@import url(/x.css);":                                          Import,
		"@IMPORT \"https://evil.test/x.css\";":                          Import,
		"@\\69mport '/x.css';":                                          Import,
		"@im/**/port '/x.css'":                                          "",
		"a { color: red":                                                Syntax,
		"a { color: red }}":                                             Syntax,
		"a { width: calc(1px }":                                         Syntax,
		"/* nic":                                                        Syntax,
		"a { content: \"x\n\" }":                                        Syntax,
		"a { background: url(/a b) }":                                   Syntax,
		"a { background: url(/a":                                        Syntax,
		"a\x00{}":                                                       Syntax,
		"\xff":                                                          Syntax,
		strings.Repeat("a", MaxBytes+1):                                 TooLong,
	} {
		_, err := Check(s)
		var e *Error
		if errors.As(err, &e); want == "" && err != nil || want != "" && (e == nil || e.Reason != want) {
			t.Errorf("%.60q: %v, want %s", s, err, want)
		}
	}
	var e *Error
	if _, err := Check("a {}\n\nb { background: url(http://evil.test) }"); !errors.As(err, &e) || e.Line != 3 || e.What != "http://evil.test" {
		t.Errorf("%v", err)
	}
}

func FuzzCheck(f *testing.F) {
	f.Add("a { b: url('/x') }")
	f.Add("@media\\")
	f.Fuzz(func(t *testing.T, s string) { Check(s) })
}
