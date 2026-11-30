package game

import (
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/content"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/match"
)

// Day is one playable puzzle with a matcher per question.
type Day struct {
	Date      string
	Number    int
	Rerun     bool
	Questions []*Question
	byID      map[string]*Question
}

// Question is one prompt with everything needed to judge guesses.
type Question struct {
	ID       string // unique within the day
	Prompt   string
	Hint     string
	FromDate string // set when the question is a rerun
	Answers  []*content.Answer
	Wrong    []content.Wrong
	matcher  *match.Matcher
	byID     map[string]*content.Answer
}

// BuildDay assembles a playable day: the scheduled one, or a rerun.
func BuildDay(ill *content.Illion, date string) (*Day, error) {
	p, err := ill.Puzzle(date)
	if err != nil {
		return nil, err
	}
	day := &Day{Date: date, Number: ill.PuzzleNumber(date), Rerun: p.Rerun, byID: map[string]*Question{}}
	for _, pq := range p.Questions {
		gq := &Question{
			ID: pq.ID, Prompt: pq.Question.Prompt, Hint: pq.Question.Hint, FromDate: pq.FromDate,
			Wrong: pq.Answers.Wrong, byID: map[string]*content.Answer{},
		}
		var entries []match.Entry
		for i := range pq.Answers.Answers {
			a := &pq.Answers.Answers[i]
			gq.Answers = append(gq.Answers, a)
			gq.byID[a.ID] = a
			entries = append(entries, match.Entry{ID: a.ID, Name: a.Name, Aliases: a.Aliases})
		}
		for _, w := range pq.Answers.Wrong {
			entries = append(entries, match.Entry{
				ID: WrongID(w.Name), Name: w.Name, Aliases: w.Aliases, Wrong: true, Reason: w.Reason,
			})
		}
		gq.matcher = match.New(entries)
		day.Questions = append(day.Questions, gq)
		day.byID[gq.ID] = gq
	}
	return day, nil
}

// WrongID is the id a known wrong answer is logged under.
func WrongID(name string) string { return "wrong:" + content.Slugify(name) }

// Question finds a question by id.
func (d *Day) Question(id string) (*Question, bool) {
	q, ok := d.byID[id]
	return q, ok
}

// Match judges one guess.
func (q *Question) Match(input string) match.Result { return q.matcher.Match(input) }

// Answer finds a valid answer by id.
func (q *Question) Answer(id string) (*content.Answer, bool) {
	a, ok := q.byID[id]
	return a, ok
}

// WrongReason finds why a logged wrong answer is wrong.
func (q *Question) WrongReason(id string) string {
	for _, w := range q.Wrong {
		if WrongID(w.Name) == id {
			return w.Reason
		}
	}
	return ""
}
