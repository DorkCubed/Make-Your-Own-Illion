package content

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Illion is a whole game folder loaded into memory.
type Illion struct {
	Dir       string
	Config    Config
	Theme     Theme
	Questions QuestionsFile
	Answers   map[string]*AnswersFile // keyed by date
	// PoolAnswers holds answers for <pool> questions (answers/pool.xml), so
	// questions are ready to play the moment they're scheduled.
	PoolAnswers *AnswersFile
	Location    *time.Location
}

// PoolDate is the "date" of answers/pool.xml.
const PoolDate = "pool"

// File names inside an illion folder.
const (
	ConfigFile    = "illion.xml"
	ThemeFile     = "theme.xml"
	QuestionsName = "questions.xml"
	AnswersDir    = "answers"
)

// Load reads an illion folder. It only fails on unreadable or malformed
// files; semantic problems are reported by Validate.
func Load(dir string) (*Illion, error) {
	ill := &Illion{Dir: dir, Answers: map[string]*AnswersFile{}}

	if err := readXML(filepath.Join(dir, ConfigFile), &ill.Config); err != nil {
		return nil, err
	}
	ill.Config.ApplyDefaults()

	themePath := filepath.Join(dir, ThemeFile)
	if _, err := os.Stat(themePath); err == nil {
		if err := readXML(themePath, &ill.Theme); err != nil {
			return nil, err
		}
	} else {
		ill.Theme = DefaultTheme()
	}
	ill.Theme.ApplyDefaults()

	if err := readXML(filepath.Join(dir, QuestionsName), &ill.Questions); err != nil {
		return nil, err
	}
	trimQ := func(q *Question) {
		q.Prompt = strings.TrimSpace(q.Prompt)
		q.Hint = strings.TrimSpace(q.Hint)
		q.Contexts = trimAll(q.Contexts)
		for k := range q.Candidates {
			q.Candidates[k].Name = strings.TrimSpace(q.Candidates[k].Name)
		}
	}
	for i := range ill.Questions.Days {
		for j := range ill.Questions.Days[i].Questions {
			trimQ(&ill.Questions.Days[i].Questions[j])
		}
	}
	for i := range ill.Questions.Pool {
		trimQ(&ill.Questions.Pool[i])
	}

	entries, err := os.ReadDir(filepath.Join(dir, AnswersDir))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".xml") {
			continue
		}
		var af AnswersFile
		if err := readXML(filepath.Join(dir, AnswersDir, e.Name()), &af); err != nil {
			return nil, err
		}
		af.trim()
		if af.Date == "" {
			af.Date = strings.TrimSuffix(e.Name(), ".xml")
		}
		if af.Date == PoolDate {
			ill.PoolAnswers = &af
			continue
		}
		ill.Answers[af.Date] = &af
	}

	loc, err := time.LoadLocation(ill.Config.Timezone)
	if err != nil {
		return nil, fmt.Errorf("%s: unknown timezone %q", ConfigFile, ill.Config.Timezone)
	}
	ill.Location = loc
	return ill, nil
}

func (af *AnswersFile) trim() {
	for i := range af.Questions {
		q := &af.Questions[i]
		for j := range q.Answers {
			a := &q.Answers[j]
			a.Name = strings.TrimSpace(a.Name)
			a.Note = strings.TrimSpace(a.Note)
			a.Wiki = strings.TrimSpace(a.Wiki)
			a.Aliases = trimAll(a.Aliases)
		}
		for j := range q.Wrong {
			w := &q.Wrong[j]
			w.Name = strings.TrimSpace(w.Name)
			w.Aliases = trimAll(w.Aliases)
		}
	}
}

func trimAll(in []string) []string {
	out := in[:0]
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func readXML(path string, v any) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	dec := xml.NewDecoder(f)
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return nil
}

// Day returns the scheduled day for a date.
func (ill *Illion) Day(date string) (*Day, bool) {
	for i := range ill.Questions.Days {
		if ill.Questions.Days[i].Date == date {
			return &ill.Questions.Days[i], true
		}
	}
	return nil, false
}

// Today is the current date in the illion's timezone.
func (ill *Illion) Today(now time.Time) string {
	return now.In(ill.Location).Format(DateLayout)
}

// PuzzleNumber is 1 on the start date. Without a start date it counts from
// the earliest scheduled day.
func (ill *Illion) PuzzleNumber(date string) int {
	start := ill.Config.Start
	if start == "" {
		dates := ill.Dates()
		if len(dates) == 0 {
			return 1
		}
		start = dates[0]
	}
	s, err1 := time.Parse(DateLayout, start)
	d, err2 := time.Parse(DateLayout, date)
	if err1 != nil || err2 != nil {
		return 0
	}
	return int(d.Sub(s).Hours()/24) + 1
}

// Dates lists scheduled dates in order.
func (ill *Illion) Dates() []string {
	var out []string
	for _, d := range ill.Questions.Days {
		out = append(out, d.Date)
	}
	sort.Strings(out)
	return out
}

// AnswersPath is where a day's answers live.
func (ill *Illion) AnswersPath(date string) string {
	return filepath.Join(ill.Dir, AnswersDir, date+".xml")
}

// Slug is a short, URL-safe name for the game.
func (ill *Illion) Slug() string {
	return Slugify(ill.Config.Name)
}
