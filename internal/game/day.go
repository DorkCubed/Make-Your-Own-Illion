package game

import (
	"fmt"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/content"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/match"
)

// Day is one playable puzzle with a matcher per question.
type Day struct {
	Date      string
	Number    int
	Questions []*Question
	byID      map[string]*Question
}

// Question is one prompt with everything needed to judge guesses.
type Question struct {
	ID      string
	Prompt  string
	Hint    string
	Answers []*content.Answer
	Wrong   []content.Wrong
	matcher *match.Matcher
	byID    map[string]*content.Answer
}

// BuildDay assembles a playable day from questions.xml and answers/<date>.xml.
func BuildDay(ill *content.Illion, date string) (*Day, error) {
	d, ok := ill.Day(date)
	if !ok {
		return nil, fmt.Errorf("nothing scheduled for %s", date)
	}
	af, ok := ill.Answers[date]
	if !ok {
		return nil, fmt.Errorf("%s has no answers yet", date)
	}
	day := &Day{Date: date, Number: ill.PuzzleNumber(date), byID: map[string]*Question{}}
	for _, q := range d.Questions {
		aq := af.Question(q.ID)
		if aq == nil {
			return nil, fmt.Errorf("%s/%s has no answers", date, q.ID)
		}
		gq := &Question{ID: q.ID, Prompt: q.Prompt, Hint: q.Hint, Wrong: aq.Wrong, byID: map[string]*content.Answer{}}
		var entries []match.Entry
		for i := range aq.Answers {
			a := &aq.Answers[i]
			gq.Answers = append(gq.Answers, a)
			gq.byID[a.ID] = a
			entries = append(entries, match.Entry{ID: a.ID, Name: a.Name, Aliases: a.Aliases})
		}
		for _, w := range aq.Wrong {
			entries = append(entries, match.Entry{
				ID: "wrong:" + content.Slugify(w.Name), Name: w.Name, Aliases: w.Aliases,
				Wrong: true, Reason: w.Reason,
			})
		}
		gq.matcher = match.New(entries)
		day.Questions = append(day.Questions, gq)
		day.byID[q.ID] = gq
	}
	return day, nil
}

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
