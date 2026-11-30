package content

import (
	"errors"
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"sort"
	"time"
)

// Puzzle is what gets played on one date: either the day scheduled in
// questions.xml, or - on a date nothing is scheduled for - a rerun of past
// questions.
type Puzzle struct {
	Date      string
	Rerun     bool
	Questions []PuzzleQuestion
}

// PuzzleQuestion is one question of a puzzle with its answers.
type PuzzleQuestion struct {
	ID       string // unique within the puzzle: the question id, or "id@date" in a rerun
	Question Question
	Answers  *AnswerQuestion
	FromDate string // the date it was first played ("" unless this is a rerun)
}

// ErrNoPuzzle means nothing can be played on that date.
var ErrNoPuzzle = errors.New("no puzzle")

// Puzzle resolves the puzzle for a date.
func (ill *Illion) Puzzle(date string) (*Puzzle, error) {
	if day, ok := ill.Day(date); ok {
		af, ok := ill.Answers[date]
		if !ok {
			return nil, fmt.Errorf("%s has no answers yet: %w", date, ErrNoPuzzle)
		}
		p := &Puzzle{Date: date}
		for _, q := range day.Questions {
			aq := af.Question(q.ID)
			if aq == nil {
				return nil, fmt.Errorf("%s/%s has no answers: %w", date, q.ID, ErrNoPuzzle)
			}
			p.Questions = append(p.Questions, PuzzleQuestion{ID: q.ID, Question: q, Answers: aq})
		}
		return p, nil
	}
	if ill.Config.Schedule.Fallback != "rerun" {
		return nil, fmt.Errorf("nothing scheduled for %s: %w", date, ErrNoPuzzle)
	}
	return ill.rerun(date)
}

// rerun picks a random - but for a given date always the same - selection of
// questions from earlier days. Questions first played within the cooldown are
// skipped while there are enough older ones.
func (ill *Illion) rerun(date string) (*Puzzle, error) {
	dates := ill.Dates()
	if len(dates) == 0 || date < dates[0] {
		return nil, fmt.Errorf("nothing scheduled for %s: %w", date, ErrNoPuzzle)
	}
	cutoff := addDaysTo(date, -ill.Config.Schedule.Cooldown)
	var all, old []PuzzleQuestion
	for _, d := range dates {
		if d >= date {
			break
		}
		af, ok := ill.Answers[d]
		if !ok {
			continue
		}
		day, _ := ill.Day(d)
		for _, q := range day.Questions {
			aq := af.Question(q.ID)
			if aq == nil || len(aq.Answers) == 0 {
				continue
			}
			pq := PuzzleQuestion{ID: q.ID + "@" + d, Question: q, Answers: aq, FromDate: d}
			all = append(all, pq)
			if d <= cutoff {
				old = append(old, pq)
			}
		}
	}
	n := ill.rerunSize()
	pool := old
	if len(pool) < n {
		pool = all
	}
	if len(pool) == 0 {
		return nil, fmt.Errorf("nothing to rerun on %s: %w", date, ErrNoPuzzle)
	}
	h := fnv.New64a()
	h.Write([]byte(ill.Slug() + "/" + date))
	rng := rand.New(rand.NewPCG(h.Sum64(), 0x1111))
	picked := append([]PuzzleQuestion(nil), pool...)
	rng.Shuffle(len(picked), func(i, j int) { picked[i], picked[j] = picked[j], picked[i] })
	if len(picked) > n {
		picked = picked[:n]
	}
	return &Puzzle{Date: date, Rerun: true, Questions: picked}, nil
}

// rerunSize is the configured number of rerun questions, or the size of a
// typical (median) scheduled day.
// QuestionsPerDay is <schedule questions>, or the size of a typical day.
func (ill *Illion) QuestionsPerDay() int { return ill.rerunSize() }

func (ill *Illion) rerunSize() int {
	if n := ill.Config.Schedule.Questions; n > 0 {
		return n
	}
	var sizes []int
	for _, d := range ill.Questions.Days {
		sizes = append(sizes, len(d.Questions))
	}
	if len(sizes) == 0 {
		return 3
	}
	sort.Ints(sizes)
	return max(1, sizes[len(sizes)/2])
}

// Playable reports whether anything can be played on a date.
func (ill *Illion) Playable(date string) bool {
	_, err := ill.Puzzle(date)
	return err == nil
}

// PlayableDates lists every playable date from the first scheduled day up to
// and including `through`, newest first.
func (ill *Illion) PlayableDates(through string) []string {
	dates := ill.Dates()
	if len(dates) == 0 {
		return nil
	}
	var out []string
	for d := through; d >= dates[0]; d = addDaysTo(d, -1) {
		if ill.Playable(d) {
			out = append(out, d)
		}
		if len(out) > 3660 { // ten years is plenty for an archive
			break
		}
	}
	return out
}

func addDaysTo(date string, n int) string {
	t, err := time.Parse(DateLayout, date)
	if err != nil {
		return date
	}
	return t.AddDate(0, 0, n).Format(DateLayout)
}

// RunwayWarnDays: warn when fewer days than this have new questions.
const RunwayWarnDays = 3

// QuestionRunway counts the days, starting today, that will get new
// questions - scheduled days, then pool questions filling the empty dates a
// day's worth at a time - and the last such date. After that, players get
// reruns of past questions.
func (ill *Illion) QuestionRunway(today string) (days int, last string) {
	scheduled := map[string]bool{}
	for _, d := range ill.Questions.Days {
		scheduled[d.Date] = true
	}
	pool, per := len(ill.Questions.Pool), ill.QuestionsPerDay()
	for d, i := today, 0; i < 3660; d, i = addDaysTo(d, 1), i+1 {
		switch {
		case scheduled[d]:
		case pool > 0:
			pool -= per
		default:
			return days, last
		}
		days, last = days+1, d
	}
	return days, last
}
