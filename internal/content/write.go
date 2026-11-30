package content

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/textnorm"
)

// MarshalAnswers renders an answers file. It is hand-rolled rather than
// encoding/xml so the output stays pleasant to review in a git diff
// (no &#39; for apostrophes, one answer per block, stable attribute order).
func MarshalAnswers(af *AnswersFile) []byte {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString("<!--\n")
	b.WriteString("  Answers for " + af.Date + ".\n")
	b.WriteString("  tier:     which rarity band the answer is in (see illion.xml)\n")
	b.WriteString("  share:    estimated fraction of players who'd give this answer\n")
	b.WriteString("  rarity:   % of players who'd give a more popular answer (0 = the most popular)\n")
	b.WriteString("  reviewed: set to true once you've checked it; autofill won't change its tier again\n")
	b.WriteString("  locked:   set to true to freeze it completely (autofill and player data leave it alone)\n")
	b.WriteString("-->\n")
	b.WriteString("<answers")
	attr(&b, "date", af.Date)
	if af.Generated != "" {
		attr(&b, "generated", af.Generated)
	}
	if af.Source != "" {
		attr(&b, "source", af.Source)
	}
	b.WriteString(">\n")
	for _, q := range af.Questions {
		b.WriteString("  <question")
		attr(&b, "id", q.ID)
		b.WriteString(">\n")
		for _, a := range q.Answers {
			b.WriteString("    <answer")
			attr(&b, "id", a.ID)
			attr(&b, "tier", a.Tier)
			if a.Share > 0 {
				attr(&b, "share", FormatShare(a.Share))
			}
			if a.Rarity > 0 {
				attr(&b, "rarity", strconv.FormatFloat(a.Rarity, 'f', 1, 64))
			}
			attr(&b, "reviewed", strconv.FormatBool(a.Reviewed))
			if a.Locked {
				attr(&b, "locked", "true")
			}
			b.WriteString(">\n")
			elem(&b, 6, "name", a.Name)
			for _, al := range a.Aliases {
				elem(&b, 6, "alias", al)
			}
			if a.Wiki != "" {
				elem(&b, 6, "wiki", a.Wiki)
			}
			if a.Signals != nil {
				b.WriteString("      <signals")
				attr(&b, "sitelinks", strconv.Itoa(a.Signals.Sitelinks))
				if len(a.Signals.Items) == 0 {
					b.WriteString("/>\n")
				} else {
					b.WriteString(">\n")
					for _, s := range a.Signals.Items {
						b.WriteString("        <signal")
						attr(&b, "kind", s.Kind)
						attr(&b, "project", s.Project)
						if s.Title != "" {
							attr(&b, "title", s.Title)
						}
						attr(&b, "value", strconv.FormatFloat(s.Value, 'f', -1, 64))
						b.WriteString("/>\n")
					}
					b.WriteString("      </signals>\n")
				}
			}
			if a.Note != "" {
				elem(&b, 6, "note", a.Note)
			}
			b.WriteString("    </answer>\n")
		}
		for _, w := range q.Wrong {
			b.WriteString("    <wrong")
			attr(&b, "reason", w.Reason)
			b.WriteString(">")
			b.WriteString("<name>" + escText(w.Name) + "</name>")
			for _, al := range w.Aliases {
				b.WriteString("<alias>" + escText(al) + "</alias>")
			}
			b.WriteString("</wrong>\n")
		}
		b.WriteString("  </question>\n")
	}
	b.WriteString("</answers>\n")
	return b.Bytes()
}

// WriteAnswers saves a day's answers into the illion folder.
func (ill *Illion) WriteAnswers(af *AnswersFile) error {
	path := ill.AnswersPath(af.Date)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, MarshalAnswers(af), 0o644)
}

func attr(b *bytes.Buffer, name, val string) {
	b.WriteString(" " + name + `="` + escAttr(val) + `"`)
}

func elem(b *bytes.Buffer, indent int, name, val string) {
	b.WriteString(strings.Repeat(" ", indent) + "<" + name + ">" + escText(val) + "</" + name + ">\n")
}

var textEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
var attrEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", `"`, "&quot;", "\n", "&#10;", "\r", "", "\t", "&#9;")

func escText(s string) string { return textEscaper.Replace(s) }
func escAttr(s string) string { return attrEscaper.Replace(s) }

// Slugify turns a name into a stable lowercase id: "Lionel Messi" -> "lionel-messi".
func Slugify(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range textnorm.Fold(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.TrimRight(b.String(), "-")
}
