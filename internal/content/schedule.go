package content

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Scheduled is one day `illion schedule` created.
type Scheduled struct {
	Date      string
	Questions []string
}

// SchedulePool moves questions from <pool> onto empty dates in questions.xml,
// perDay at a time, in pool order. The file is edited as text so comments
// and formatting survive. Dates are filled in the order given; filling stops
// when the pool runs out.
func (ill *Illion) SchedulePool(dates []string, perDay int) ([]Scheduled, error) {
	path := filepath.Join(ill.Dir, QuestionsName)
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	out, done, err := schedulePool(raw, dates, perDay)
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

func schedulePool(raw []byte, dates []string, perDay int) ([]byte, []Scheduled, error) {
	if perDay <= 0 {
		return nil, nil, fmt.Errorf("perDay must be positive")
	}
	dec := xml.NewDecoder(bytes.NewReader(raw))
	var (
		depth         int
		inPool        bool
		poolStart     = -1
		rootEnd       = -1
		questions     []span
		current       *span
		questionDepth int
		scheduled     = map[string]bool{}
	)
	for {
		off := int(dec.InputOffset())
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", QuestionsName, err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			switch {
			case depth == 2 && t.Name.Local == "pool":
				inPool, poolStart = true, off
			case depth == 2 && t.Name.Local == "day":
				for _, a := range t.Attr {
					if a.Name.Local == "date" {
						scheduled[a.Value] = true
					}
				}
			case inPool && depth == 3 && t.Name.Local == "question":
				current = &span{start: off}
				questionDepth = depth
				for _, a := range t.Attr {
					if a.Name.Local == "id" {
						current.id = a.Value
					}
				}
			}
		case xml.EndElement:
			if current != nil && depth == questionDepth && t.Name.Local == "question" {
				current.end = int(dec.InputOffset())
				questions = append(questions, *current)
				current = nil
			}
			if depth == 2 && t.Name.Local == "pool" {
				inPool = false
			}
			if depth == 1 {
				rootEnd = off
			}
			depth--
		}
	}
	if rootEnd < 0 {
		return nil, nil, fmt.Errorf("%s: no closing </questions>", QuestionsName)
	}

	// Plan the days.
	var done []Scheduled
	var take []span
	next := 0
	for _, d := range dates {
		if scheduled[d] {
			continue
		}
		if next+perDay > len(questions) {
			break
		}
		day := Scheduled{Date: d}
		for _, q := range questions[next : next+perDay] {
			day.Questions = append(day.Questions, q.id)
			take = append(take, q)
		}
		next += perDay
		done = append(done, day)
	}
	if len(done) == 0 {
		return raw, nil, nil
	}

	// Build the new <day> blocks from the questions' original text.
	var block strings.Builder
	for i, d := range done {
		fmt.Fprintf(&block, "  <day date=\"%s\">\n", d.Date)
		for _, q := range take[i*perDay : (i+1)*perDay] {
			s, _ := lineSpan(raw, q)
			block.Write(raw[s:q.end])
			block.WriteString("\n")
		}
		block.WriteString("  </day>\n\n")
	}

	// Cut the taken questions out of the pool (back to front so offsets hold),
	// then insert the days before <pool> (or before </questions>).
	out := append([]byte(nil), raw...)
	for i := len(take) - 1; i >= 0; i-- {
		s, e := lineSpan(out, take[i])
		out = append(out[:s], out[e:]...)
	}
	at := rootEnd
	if poolStart >= 0 {
		at = poolStart
	}
	at = lineStart(out, at)
	out = append(out[:at], append([]byte(block.String()), out[at:]...)...)
	return out, done, nil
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
