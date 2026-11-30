// Package manage is the hands-off part of running an illion: adding a
// question (which fills its answers straight away), and the daily upkeep the
// server does by itself - moving the oldest pool questions onto today and
// tomorrow, and making sure every scheduled question has answers.
//
// Order of play: scheduled days first, then the pool oldest-first, and only
// when the pool is empty a repeatable random rerun of past questions.
package manage

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/autofill"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/content"
)

// Mu serialises every change to an illion's files across the process (the
// server's upkeep, the admin page, and git sync).
var Mu sync.Mutex

// Options configures upkeep.
type Options struct {
	Wiki autofill.Wiki // nil: don't fetch anything (manual rarity, or offline)
	Now  time.Time
	Log  io.Writer
	Lead int // days ahead to prepare besides today (default 1)
}

func (o *Options) defaults() {
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	if o.Log == nil {
		o.Log = io.Discard
	}
	if o.Lead <= 0 {
		o.Lead = 1
	}
}

// Report says what upkeep did.
type Report struct {
	Scheduled []content.Scheduled
	Filled    []string // "date/question" or "pool/question" ids given answers
	Warnings  []string
}

func (r Report) String() string {
	var parts []string
	for _, d := range r.Scheduled {
		parts = append(parts, fmt.Sprintf("scheduled %s: %s", d.Date, strings.Join(d.Questions, ", ")))
	}
	if len(r.Filled) > 0 {
		parts = append(parts, "answered "+strings.Join(r.Filled, ", "))
	}
	if len(parts) == 0 {
		return "nothing to do"
	}
	return strings.Join(parts, "; ")
}

// AddQuestions appends questions to the bottom of the pool, fills their
// answers (when a Wiki is given), and schedules them if a day is waiting.
func AddQuestions(ctx context.Context, dir string, qs []content.Question, o Options) ([]content.Question, Report, error) {
	o.defaults()
	Mu.Lock()
	ill, err := content.Load(dir)
	if err != nil {
		Mu.Unlock()
		return nil, Report{}, err
	}
	var added []content.Question
	for _, q := range qs {
		a, err := ill.AppendToPool(q)
		if err != nil {
			Mu.Unlock()
			return added, Report{}, err
		}
		added = append(added, a)
	}
	Mu.Unlock()
	rep, err := Maintain(ctx, dir, o)
	return added, rep, err
}

// Maintain readies today and the next Lead days: pool questions get answers,
// empty dates get the oldest pool questions (with their answers), and any
// scheduled question still missing answers is autofilled.
func Maintain(ctx context.Context, dir string, o Options) (Report, error) {
	o.defaults()
	Mu.Lock()
	defer Mu.Unlock()
	var rep Report
	ill, err := content.Load(dir)
	if err != nil {
		return rep, err
	}
	auto := o.Wiki != nil && !ill.Config.Rarity.Manual
	aopts := autofill.Options{Now: o.Now, Log: o.Log}

	// 1. Answers for anything waiting in the pool.
	if auto && len(ill.Questions.Pool) > 0 {
		r, err := autofill.RunPool(ctx, ill, o.Wiki, aopts)
		rep.add(r)
		if err != nil {
			return rep, err
		}
	}

	// 2. Oldest pool questions onto empty dates (a short day rather than
	// leaving leftovers behind).
	today := ill.Today(o.Now)
	var dates []string
	for i := 0; i <= o.Lead; i++ {
		dates = append(dates, addDays(today, i))
	}
	done, err := ill.SchedulePool(dates, ill.QuestionsPerDay(), true)
	if err != nil {
		return rep, err
	}
	rep.Scheduled = done
	if len(done) > 0 {
		if ill, err = content.Load(dir); err != nil {
			return rep, err
		}
		if err := moveAnswers(ill, done); err != nil {
			return rep, err
		}
	}

	// 3. Anything scheduled in the window still without answers.
	if auto {
		if ill, err = content.Load(dir); err != nil {
			return rep, err
		}
		results, err := autofill.Run(ctx, ill, o.Wiki, autofill.Options{Dates: dates, Now: o.Now, Log: o.Log})
		for _, r := range results {
			if r.Date != "" && len(r.Warnings) == 1 && r.Warnings[0] == "nothing scheduled" {
				continue // reruns cover it
			}
			rep.add(r)
		}
		if err != nil {
			return rep, err
		}
	}
	return rep, nil
}

func (rep *Report) add(r autofill.Result) {
	for _, id := range r.Filled {
		rep.Filled = append(rep.Filled, r.Date+"/"+id)
	}
	rep.Warnings = append(rep.Warnings, r.Warnings...)
}

// moveAnswers takes freshly scheduled questions' answers out of
// answers/pool.xml and into answers/<date>.xml.
func moveAnswers(ill *content.Illion, done []content.Scheduled) error {
	pool := ill.PoolAnswers
	if pool == nil {
		return nil
	}
	moved := false
	for _, d := range done {
		af := ill.Answers[d.Date]
		if af == nil {
			af = &content.AnswersFile{Date: d.Date, Generated: pool.Generated, Source: pool.Source}
		}
		changed := false
		for _, qid := range d.Questions {
			for i, aq := range pool.Questions {
				if aq.ID == qid {
					af.Questions = append(af.Questions, aq)
					pool.Questions = append(pool.Questions[:i], pool.Questions[i+1:]...)
					changed, moved = true, true
					break
				}
			}
		}
		if changed {
			if err := ill.WriteAnswers(af); err != nil {
				return err
			}
		}
	}
	if moved {
		return ill.WriteAnswers(pool)
	}
	return nil
}

// ParseCandidate reads one answer as typed by a person:
//
//	Up                                  just a name
//	Up | Up (2009 film)                 name | Wikipedia article
//	Up | Up (2009 film) | Carl, Russell name | article | aliases
func ParseCandidate(line string) (content.Candidate, bool) {
	parts := strings.Split(line, "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	if parts[0] == "" {
		return content.Candidate{}, false
	}
	c := content.Candidate{Name: parts[0]}
	if len(parts) > 1 && parts[1] != "" {
		c.Wiki = parts[1]
	}
	if len(parts) > 2 {
		var aliases []string
		for _, a := range strings.Split(parts[2], ",") {
			if a = strings.TrimSpace(a); a != "" {
				aliases = append(aliases, a)
			}
		}
		c.Aliases = strings.Join(aliases, "|")
	}
	return c, true
}

// ParseCandidates reads one candidate per line (or separated by ";").
func ParseCandidates(text string) []content.Candidate {
	var out []content.Candidate
	text = strings.ReplaceAll(text, ";", "\n")
	for _, line := range strings.Split(text, "\n") {
		if c, ok := ParseCandidate(line); ok {
			out = append(out, c)
		}
	}
	return out
}

func addDays(date string, n int) string {
	t, err := time.Parse(content.DateLayout, date)
	if err != nil {
		return date
	}
	return t.AddDate(0, 0, n).Format(content.DateLayout)
}
