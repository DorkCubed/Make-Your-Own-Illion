// Package textnorm folds free-text answers into comparable keys.
package textnorm

import (
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// Letters that don't decompose into "base + accent" under NFKD.
var special = strings.NewReplacer(
	"ß", "ss", "æ", "ae", "œ", "oe", "ø", "o", "đ", "d", "ð", "d",
	"ł", "l", "þ", "th", "ı", "i", "ħ", "h",
)

// Fold lowercases and strips accents: "Kaká Müller" -> "kaka muller".
func Fold(s string) string {
	t := transform.Chain(norm.NFKD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	out, _, err := transform.String(t, strings.ToLower(s))
	if err != nil {
		out = strings.ToLower(s)
	}
	return special.Replace(out)
}

var apostrophes = strings.NewReplacer("'", "", "’", "", "‘", "", "`", "", "´", "")

// Key turns an answer into its matching key:
// "The Ballon d'Or!" -> "ballon dor", "Bosnia & Herzegovina" -> "bosnia and herzegovina".
func Key(s string) string {
	s = Fold(s)
	s = apostrophes.Replace(s)
	s = strings.ReplaceAll(s, "&", " and ")
	var b strings.Builder
	space := true
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			space = false
		} else if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	out := strings.TrimSpace(b.String())
	if strings.HasPrefix(out, "the ") && len(out) > 4 {
		out = out[4:]
	}
	return out
}

// Compact is Key with the spaces removed, so "van basten" == "vanbasten".
func Compact(key string) string { return strings.ReplaceAll(key, " ", "") }
