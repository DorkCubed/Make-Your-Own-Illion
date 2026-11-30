// Package i18n holds the game page's interface text in several languages.
//
// Every string has an English original. A locale only needs the strings it
// translates; anything missing falls back to English. Creators pick a locale
// with <ui lang="pt"> in illion.xml and can override any single line with
// <text key="play">Bora!</text>.
//
// Keys ending in _one / _other are plural forms; the page picks one by count.
package i18n

import (
	"embed"
	"encoding/json"
	"path"
	"sort"
	"strings"
)

//go:embed locales/*.json
var files embed.FS

var locales = map[string]map[string]string{}

func init() {
	entries, err := files.ReadDir("locales")
	if err != nil {
		panic(err)
	}
	for _, e := range entries {
		raw, err := files.ReadFile(path.Join("locales", e.Name()))
		if err != nil {
			panic(err)
		}
		m := map[string]string{}
		if err := json.Unmarshal(raw, &m); err != nil {
			panic("i18n: " + e.Name() + ": " + err.Error())
		}
		locales[strings.TrimSuffix(e.Name(), ".json")] = m
	}
}

// Languages lists the built-in locales.
func Languages() []string {
	var out []string
	for l := range locales {
		out = append(out, l)
	}
	sort.Strings(out)
	return out
}

// Has reports whether a locale is built in. "pt-BR" matches "pt".
func Has(lang string) bool {
	_, ok := locales[base(lang)]
	return ok
}

// Known reports whether a key exists in the English original.
func Known(key string) bool {
	_, ok := locales["en"][key]
	return ok
}

// Strings merges English, the chosen locale and the creator's overrides.
func Strings(lang string, overrides map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range locales["en"] {
		out[k] = v
	}
	if l, ok := locales[base(lang)]; ok {
		for k, v := range l {
			out[k] = v
		}
	}
	for k, v := range overrides {
		out[k] = v
	}
	return out
}

func base(lang string) string {
	lang = strings.ToLower(strings.TrimSpace(lang))
	if i := strings.IndexAny(lang, "-_"); i > 0 {
		lang = lang[:i]
	}
	return lang
}
