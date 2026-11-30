package content

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// Scheduled is one day `illion schedule` created.
type Scheduled struct {
	Date      string
	Questions []string
}

// SchedulePool moves questions from <pool> onto empty dates in questions.xml,
// perDay at a time, oldest first. With partial, the last day may get fewer
// than perDay questions so leftovers aren't stranded. The file is edited as
// text so comments and formatting survive.
func (ill *Illion) SchedulePool(dates []string, perDay int, partial bool) ([]Scheduled, error) {
	return ill.editQuestions(func(raw []byte) ([]byte, []Scheduled, error) {
		return schedulePool(raw, dates, perDay, partial)
	})
}

// AppendToPool adds a question to the bottom of <pool>, so every question
// already waiting is played first. It returns the question with its id
// (generated from the prompt when empty, and made unique).
func (ill *Illion) AppendToPool(q Question) (Question, error) {
	var out Question
	_, err := ill.editQuestions(func(raw []byte) ([]byte, []Scheduled, error) {
		b, added, err := appendToPool(raw, q)
		out = added
		return b, []Scheduled{{}}, err
	})
	return out, err
}

func (ill *Illion) editQuestions(edit func([]byte) ([]byte, []Scheduled, error)) ([]Scheduled, error) {
	path := filepath.Join(ill.Dir, QuestionsName)
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	out, done, err := edit(raw)
	if err != nil || len(done) == 0 {
		return done, err
	}
	if err := os.WriteFile(path, out, 0o644); err != nil {
		return nil, err
	}
	return done, nil
}

type span struct {
	start, end int // byte offsets: the element itself
	id         string
}

// layout is where things are in questions.xml.
type layout struct {
	poolStart, poolEnd int // offsets of <pool> and </pool> (-1 if no pool)
	rootEnd            int // offset of </questions>
	pool               []span
	scheduled          map[string]bool
	ids                map[string]bool // every question id, scheduled or not
}

func scan(raw []byte) (*layout, error) {
	l := &layout{poolStart: -1, poolEnd: -1, rootEnd: -1, scheduled: map[string]bool{}, ids: map[string]bool{}}
	dec := xml.NewDecoder(bytes.NewReader(raw))
	var (
		depth   int
		inPool  bool
		current *span
	)
	for {
		off := int(dec.InputOffset())
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", QuestionsName, err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			switch {
			case depth == 2 && t.Name.Local == "pool":
				inPool, l.poolStart = true, off
			case depth == 2 && t.Name.Local == "day":
				l.scheduled[xmlAttr(t, "date")] = true
			case depth == 3 && t.Name.Local == "question":
				l.ids[xmlAttr(t, "id")] = true
				if inPool {
					current = &span{start: off, id: xmlAttr(t, "id")}
				}
			}
		case xml.EndElement:
			if current != nil && depth == 3 && t.Name.Local == "question" {
				current.end = int(dec.InputOffset())
				l.pool = append(l.pool, *current)
				current = nil
			}
			if depth == 2 && t.Name.Local == "pool" {
				inPool, l.poolEnd = false, off
			}
			if depth == 1 {
				l.rootEnd = off
			}
			depth--
		}
	}
	if l.rootEnd < 0 {
		return nil, fmt.Errorf("%s: no closing </questions>", QuestionsName)
	}
	return l, nil
}

func xmlAttr(t xml.StartElement, name string) string {
	for _, a := range t.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

func schedulePool(raw []byte, dates []string, perDay int, partial bool) ([]byte, []Scheduled, error) {
	if perDay <= 0 {
		return nil, nil, fmt.Errorf("perDay must be positive")
	}
	l, err := scan(raw)
	if err != nil {
		return nil, nil, err
	}

	// Plan the days, oldest pool questions first.
	var done []Scheduled
	var takes [][]span
	next := 0
	for _, d := range dates {
		if l.scheduled[d] {
			continue
		}
		n := perDay
		if left := len(l.pool) - next; left < n {
			if !partial || left == 0 {
				break
			}
			n = left
		}
		day := Scheduled{Date: d}
		for _, q := range l.pool[next : next+n] {
			day.Questions = append(day.Questions, q.id)
		}
		takes = append(takes, l.pool[next:next+n])
		next += n
		done = append(done, day)
	}
	if len(done) == 0 {
		return raw, nil, nil
	}

	// Build the new <day> blocks from the questions' original text.
	var block strings.Builder
	for i, d := range done {
		fmt.Fprintf(&block, "  <day date=\"%s\">\n", d.Date)
		for _, q := range takes[i] {
			s, _ := lineSpan(raw, q)
			block.Write(raw[s:q.end])
			block.WriteString("\n")
		}
		block.WriteString("  </day>\n\n")
	}

	// Cut the taken questions out of the pool (back to front so offsets hold),
	// then insert the days before <pool> (or before </questions>).
	out := append([]byte(nil), raw...)
	for i := next - 1; i >= 0; i-- {
		s, e := lineSpan(out, l.pool[i])
		out = append(out[:s], out[e:]...)
	}
	at := l.rootEnd
	if l.poolStart >= 0 {
		at = l.poolStart
	}
	at = lineStart(out, at)
	out = append(out[:at], append([]byte(block.String()), out[at:]...)...)
	return out, done, nil
}

func appendToPool(raw []byte, q Question) ([]byte, Question, error) {
	l, err := scan(raw)
	if err != nil {
		return nil, q, err
	}
	q.Prompt = strings.TrimSpace(q.Prompt)
	if q.Prompt == "" {
		return nil, q, fmt.Errorf("a question needs a prompt")
	}
	base := q.ID
	if base == "" {
		base = QuestionID(q.Prompt)
	}
	q.ID = base
	for n := 2; l.ids[q.ID]; n++ {
		q.ID = fmt.Sprintf("%s-%d", base, n)
	}
	text := questionXML(q)
	var out []byte
	if l.poolEnd >= 0 {
		at := lineStart(raw, l.poolEnd)
		out = append(append(append([]byte(nil), raw[:at]...), text...), raw[at:]...)
	} else {
		at := lineStart(raw, l.rootEnd)
		block := "  <pool>\n" + text + "  </pool>\n\n"
		out = append(append(append([]byte(nil), raw[:at]...), block...), raw[at:]...)
	}
	return out, q, nil
}

// QuestionID makes a short id from a prompt: "Name a Pixar film" -> "name-a-pixar-film".
func QuestionID(prompt string) string {
	id := Slugify(prompt)
	for utf8.RuneCountInString(id) > 40 {
		i := strings.LastIndexByte(id[:min(len(id), 40)], '-')
		if i <= 0 {
			id = id[:40]
			break
		}
		id = id[:i]
	}
	if id == "" {
		id = "question"
	}
	return id
}

func questionXML(q Question) string {
	var b strings.Builder
	fmt.Fprintf(&b, "    <question id=\"%s\">\n", escAttr(q.ID))
	fmt.Fprintf(&b, "      <prompt>%s</prompt>\n", escText(q.Prompt))
	if h := strings.TrimSpace(q.Hint); h != "" {
		fmt.Fprintf(&b, "      <hint>%s</hint>\n", escText(h))
	}
	for _, c := range q.Contexts {
		if c = strings.TrimSpace(c); c != "" {
			fmt.Fprintf(&b, "      <context>%s</context>\n", escText(c))
		}
	}
	if len(q.Candidates) > 0 {
		b.WriteString("      <candidates>\n")
		for _, c := range q.Candidates {
			b.WriteString("        <candidate")
			if c.Wiki != "" && c.Wiki != c.Name {
				fmt.Fprintf(&b, " wiki=\"%s\"", escAttr(c.Wiki))
			}
			if c.Aliases != "" {
				fmt.Fprintf(&b, " aliases=\"%s\"", escAttr(c.Aliases))
			}
			fmt.Fprintf(&b, ">%s</candidate>\n", escText(strings.TrimSpace(c.Name)))
		}
		b.WriteString("      </candidates>\n")
	}
	for _, s := range q.Sources {
		fmt.Fprintf(&b, "      <source kind=\"%s\" name=\"%s\"/>\n", escAttr(s.Kind), escAttr(s.Name))
	}
	b.WriteString("    </question>\n")
	return b.String()
}

// lineSpan widens an element's span to its whole line(s) when it sits on
// lines of its own, so removing it leaves no blank line behind.
func lineSpan(raw []byte, q span) (int, int) {
	s, e := q.start, q.end
	if ls := lineStart(raw, s); len(bytes.TrimSpace(raw[ls:s])) == 0 {
		s = ls
	}
	rest := raw[e:]
	if nl := bytes.IndexByte(rest, '\n'); nl >= 0 && len(bytes.TrimSpace(rest[:nl])) == 0 {
		e += nl + 1
	}
	return s, e
}

func lineStart(raw []byte, at int) int {
	ls := bytes.LastIndexByte(raw[:at], '\n') + 1
	if len(bytes.TrimSpace(raw[ls:at])) != 0 {
		return at
	}
	return ls
}

// RemoveFromPool deletes a question that hasn't been played yet.
func (ill *Illion) RemoveFromPool(id string) error {
	_, err := ill.editQuestions(func(raw []byte) ([]byte, []Scheduled, error) {
		l, err := scan(raw)
		if err != nil {
			return nil, nil, err
		}
		for _, q := range l.pool {
			if q.id == id {
				s, e := lineSpan(raw, q)
				return append(append([]byte(nil), raw[:s]...), raw[e:]...), []Scheduled{{}}, nil
			}
		}
		return nil, nil, fmt.Errorf("no question %q in the pool", id)
	})
	return err
}
