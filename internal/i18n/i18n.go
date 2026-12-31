// Package i18n holds every text of the interface and the command line, one
// JSON file per language.
package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"strings"
)

//go:embed *.json
var files embed.FS

// Langs lists the supported languages; the first one is the fallback.
var Langs = []string{"cs", "en"}

var texts = load()

func load() map[string]map[string]string {
	out := map[string]map[string]string{}
	for _, l := range Langs {
		b, err := files.ReadFile(l + ".json")
		if err != nil {
			panic(err)
		}
		m := map[string]string{}
		if err := json.Unmarshal(b, &m); err != nil {
			panic(l + ".json: " + err.Error())
		}
		out[l] = m
	}
	return out
}

func Valid(lang string) bool { return texts[lang] != nil }

// Has reports whether a key exists.
func Has(key string) bool { _, ok := texts[Langs[0]][key]; return ok }

// T returns the text for key, formatted with args. Unknown keys come back as
// they are, so a mistake is visible.
func T(lang, key string, args ...any) string {
	s, ok := texts[lang][key]
	if !ok {
		if s, ok = texts[Langs[0]][key]; !ok {
			return key
		}
	}
	if len(args) == 0 {
		return s
	}
	return fmt.Sprintf(s, args...)
}

// N picks the plural form for n from "one|few|many" (English: "one|many").
func N(lang, key string, n int) string {
	forms := strings.Split(T(lang, key), "|")
	i := len(forms) - 1
	switch {
	case n == 1:
		i = 0
	case lang == "cs" && n >= 2 && n <= 4 && len(forms) > 2:
		i = 1
	}
	return fmt.Sprintf(forms[i], n)
}

// Match picks a language from an Accept-Language header, or returns "".
func Match(header string) string {
	for _, part := range strings.Split(header, ",") {
		tag, _, _ := strings.Cut(strings.TrimSpace(part), ";")
		base, _, _ := strings.Cut(strings.ToLower(tag), "-")
		if base == "sk" {
			base = "cs"
		}
		if Valid(base) {
			return base
		}
	}
	return ""
}
