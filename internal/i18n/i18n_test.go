package i18n

import (
	"regexp"
	"sort"
	"testing"
)

var placeholder = regexp.MustCompile(`\{[a-z]+\}`)

// Every translation must use exactly the placeholders of the English original
// and must not invent keys.
func TestLocalesMatchEnglish(t *testing.T) {
	en := locales["en"]
	for lang, m := range locales {
		for k, v := range m {
			orig, ok := en[k]
			if !ok {
				t.Errorf("%s: unknown key %q", lang, k)
				continue
			}
			a, b := placeholder.FindAllString(orig, -1), placeholder.FindAllString(v, -1)
			sort.Strings(a)
			sort.Strings(b)
			if len(a) != len(b) {
				t.Errorf("%s/%s: placeholders %v, English has %v", lang, k, b, a)
				continue
			}
			for i := range a {
				if a[i] != b[i] {
					t.Errorf("%s/%s: placeholders %v, English has %v", lang, k, b, a)
					break
				}
			}
		}
	}
}

func TestStrings(t *testing.T) {
	s := Strings("pt-BR", map[string]string{"play": "Bora!"})
	if s["play"] != "Bora!" || s["submit"] != "Enviar" || s["how_to_play"] != "Como jogar" {
		t.Errorf("merge = play %q submit %q", s["play"], s["submit"])
	}
	if !Has("pt-BR") || Has("xx") || !Known("submit") || Known("nope") {
		t.Error("Has/Known")
	}
}
