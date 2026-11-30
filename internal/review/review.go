// Package review is the admin page: browse the schedule and the question
// pool, add questions (answers are filled automatically), and check or edit
// any answers. `illion start` serves it behind a secret link and a password
// (see internal/admin); `illion review` serves it on localhost for people who
// edit on their own computer (e.g. GitHub Pages games). It is never part of
// a static export.
package review

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/autofill"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/content"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/manage"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/textnorm"
)

//go:embed review.html
var page []byte

// PageSize is how many rows a list shows at once.
const PageSize = 20

// Server is the admin app for one illion folder.
type Server struct {
	Dir    string
	Wiki   autofill.Wiki // nil disables fetching answers
	Now    func() time.Time
	Logger *log.Logger
	Auth   bool // behind the admin login (shows a sign-out button)
}

// Handler is the HTTP entry point. Every URL is relative, so it works under
// any prefix.
func (s *Server) Handler() http.Handler {
	if s.Now == nil {
		s.Now = time.Now
	}
	if s.Logger == nil {
		s.Logger = log.Default()
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(page)
	})
	mux.HandleFunc("GET /api/overview", s.handleOverview)
	mux.HandleFunc("GET /api/list", s.handleList)
	mux.HandleFunc("GET /api/day", s.handleDay)
	mux.HandleFunc("POST /api/day", s.guard(s.handleSaveDay))
	mux.HandleFunc("POST /api/autofill", s.guard(s.handleAutofill))
	mux.HandleFunc("GET /api/pool", s.handlePool)
	mux.HandleFunc("POST /api/pool", s.guard(s.handleSavePool))
	mux.HandleFunc("POST /api/pool/remove", s.guard(s.handleRemovePool))
	mux.HandleFunc("POST /api/questions", s.guard(s.handleAddQuestion))
	mux.HandleFunc("POST /api/maintain", s.guard(s.handleMaintain))
	return mux
}

// guard blocks cross-site requests: browsers won't send a custom header to
// another origin without a CORS preflight, which this server never allows.
func (s *Server) guard(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Illion-Review") != "1" {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "missing review header"})
			return
		}
		h(w, r)
	}
}

func (s *Server) load() (*content.Illion, error) { return content.Load(s.Dir) }

type issueJSON struct {
	Level string `json:"level"`
	File  string `json:"file"`
	Msg   string `json:"msg"`
}

func issuesJSON(issues []content.Issue) []issueJSON {
	out := []issueJSON{}
	for _, i := range issues {
		out = append(out, issueJSON{Level: i.Level.String(), File: i.File, Msg: i.Msg})
	}
	return out
}

func (s *Server) handleOverview(w http.ResponseWriter, _ *http.Request) {
	ill, err := s.load()
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"error": err.Error()})
		return
	}
	today := ill.Today(s.Now())
	upcoming, past := 0, 0
	for _, d := range ill.Questions.Days {
		if d.Date >= today {
			upcoming++
		} else {
			past++
		}
	}
	sources := []string{}
	for _, src := range ill.Config.Rarity.Sources {
		sources = append(sources, fmt.Sprintf("%s (weight %g)", src.Key(), src.Weight))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"name": ill.Config.Name, "today": today, "tiers": ill.Config.Tiers,
		"perDay": ill.QuestionsPerDay(), "sources": sources,
		"canAutofill": s.Wiki != nil && !ill.Config.Rarity.Manual,
		"issues":      issuesJSON(ill.Validate(today)),
		"counts": map[string]int{"upcoming": upcoming, "past": past, "pool": len(ill.Questions.Pool),
			"all": countQuestions(ill)},
		"pageSize": PageSize, "auth": s.Auth,
		"runway": runwayJSON(ill, today),
	})
}

// runwayJSON says how many days of new questions are left, and whether
// that's few enough to warn about.
func runwayJSON(ill *content.Illion, today string) map[string]any {
	days, last := ill.QuestionRunway(today)
	return map[string]any{"days": days, "last": last, "warn": days < content.RunwayWarnDays,
		"warnBelow": content.RunwayWarnDays, "pool": len(ill.Questions.Pool)}
}

func countQuestions(ill *content.Illion) int {
	n := len(ill.Questions.Pool)
	for _, d := range ill.Questions.Days {
		n += len(d.Questions)
	}
	return n
}

// listItem is one row of a list tab.
type listItem struct {
	Kind       string `json:"kind"` // day | pool | question
	Date       string `json:"date,omitempty"`
	Number     int    `json:"number,omitempty"`
	ID         string `json:"id,omitempty"`
	Prompt     string `json:"prompt,omitempty"`
	Questions  int    `json:"questions,omitempty"`
	Answers    int    `json:"answers"`
	Unreviewed int    `json:"unreviewed"`
	Missing    bool   `json:"missing"` // no answers at all
	Issues     int    `json:"issues,omitempty"`
	Position   int    `json:"position,omitempty"` // pool: 1 = next up
	Expected   string `json:"expected,omitempty"` // pool: likely play date
}

func countAnswers(aqs ...*content.AnswerQuestion) (answers, unreviewed int, missing bool) {
	for _, aq := range aqs {
		if aq == nil {
			missing = true
			continue
		}
		for _, a := range aq.Answers {
			answers++
			if !a.Reviewed && !a.Locked {
				unreviewed++
			}
		}
	}
	return
}

func (s *Server) handleList(w http.ResponseWriter, r *http.Request) {
	ill, err := s.load()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	today := ill.Today(s.Now())
	tab := r.URL.Query().Get("tab")
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	var items []listItem
	perFile := map[string]int{}
	for _, i := range ill.Validate(today) {
		perFile[i.File]++
	}
	dayItem := func(d content.Day) listItem {
		it := listItem{Kind: "day", Date: d.Date, Number: ill.PuzzleNumber(d.Date), Questions: len(d.Questions),
			Issues: perFile["answers/"+d.Date+".xml"]}
		af := ill.Answers[d.Date]
		var aqs []*content.AnswerQuestion
		for _, dq := range d.Questions {
			if af == nil {
				aqs = append(aqs, nil)
			} else {
				aqs = append(aqs, af.Question(dq.ID))
			}
		}
		it.Answers, it.Unreviewed, it.Missing = countAnswers(aqs...)
		return it
	}
	poolAnswers := func(id string) *content.AnswerQuestion {
		if ill.PoolAnswers == nil {
			return nil
		}
		return ill.PoolAnswers.Question(id)
	}
	switch tab {
	case "upcoming", "past":
		days := append([]content.Day(nil), ill.Questions.Days...)
		sort.Slice(days, func(i, j int) bool {
			if tab == "upcoming" {
				return days[i].Date < days[j].Date
			}
			return days[i].Date > days[j].Date
		})
		for _, d := range days {
			if (tab == "upcoming") != (d.Date >= today) {
				continue
			}
			items = append(items, dayItem(d))
		}
	case "pool":
		expected := expectedDates(ill, today, len(ill.Questions.Pool))
		for i, pq := range ill.Questions.Pool {
			it := listItem{Kind: "pool", ID: pq.ID, Prompt: pq.Prompt, Position: i + 1, Expected: expected[i]}
			it.Answers, it.Unreviewed, it.Missing = countAnswers(poolAnswers(pq.ID))
			items = append(items, it)
		}
	case "all":
		for _, d := range ill.Questions.Days {
			for _, dq := range d.Questions {
				it := listItem{Kind: "question", ID: dq.ID, Prompt: dq.Prompt, Date: d.Date, Number: ill.PuzzleNumber(d.Date)}
				if af := ill.Answers[d.Date]; af != nil {
					it.Answers, it.Unreviewed, it.Missing = countAnswers(af.Question(dq.ID))
				} else {
					it.Missing = true
				}
				items = append(items, it)
			}
		}
		sort.SliceStable(items, func(i, j int) bool { return items[i].Date > items[j].Date })
		for i, pq := range ill.Questions.Pool {
			it := listItem{Kind: "pool", ID: pq.ID, Prompt: pq.Prompt, Position: i + 1}
			it.Answers, it.Unreviewed, it.Missing = countAnswers(poolAnswers(pq.ID))
			items = append([]listItem{it}, items...)
		}
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown tab"})
		return
	}
	if q != "" {
		var kept []listItem
		for _, it := range items {
			if strings.Contains(strings.ToLower(it.Prompt+" "+it.ID+" "+it.Date), q) {
				kept = append(kept, it)
			}
		}
		items = kept
	}
	total := len(items)
	pages := max(1, (total+PageSize-1)/PageSize)
	pageNo, _ := strconv.Atoi(r.URL.Query().Get("page"))
	pageNo = min(max(pageNo, 1), pages)
	start := (pageNo - 1) * PageSize
	end := min(start+PageSize, total)
	writeJSON(w, http.StatusOK, map[string]any{"items": append([]listItem{}, items[start:end]...), "total": total, "page": pageNo, "pages": pages})
}

// expectedDates guesses when each pool question will be played: the next
// empty dates, a day's worth of questions at a time.
func expectedDates(ill *content.Illion, today string, n int) []string {
	out := make([]string, n)
	scheduled := map[string]bool{}
	for _, d := range ill.Questions.Days {
		scheduled[d.Date] = true
	}
	per := ill.QuestionsPerDay()
	t, err := time.Parse(content.DateLayout, today)
	if err != nil {
		return out
	}
	for i := 0; i < n; {
		date := t.Format(content.DateLayout)
		t = t.AddDate(0, 0, 1)
		if scheduled[date] {
			continue
		}
		for k := 0; k < per && i < n; k++ {
			out[i] = date
			i++
		}
	}
	return out
}

type dayResponse struct {
	Date      string               `json:"date"`
	Number    int                  `json:"number"`
	Questions []content.Question   `json:"questions"`
	Answers   *content.AnswersFile `json:"answers"`
	Issues    []issueJSON          `json:"issues"`
}

func (s *Server) dayResponse(ill *content.Illion, date string) (dayResponse, bool) {
	day, ok := ill.Day(date)
	if !ok {
		return dayResponse{}, false
	}
	resp := dayResponse{Date: date, Number: ill.PuzzleNumber(date), Questions: day.Questions, Answers: ill.Answers[date], Issues: []issueJSON{}}
	file := "answers/" + date + ".xml"
	for _, i := range ill.Validate(ill.Today(s.Now())) {
		if i.File == file || (i.File == content.QuestionsName && strings.Contains(i.Msg, date)) {
			resp.Issues = append(resp.Issues, issueJSON{Level: i.Level.String(), File: i.File, Msg: i.Msg})
		}
	}
	return resp, true
}

func (s *Server) handleDay(w http.ResponseWriter, r *http.Request) {
	ill, err := s.load()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	resp, ok := s.dayResponse(ill, r.URL.Query().Get("date"))
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such day"})
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleSaveDay writes an edited answers file.
func (s *Server) handleSaveDay(w http.ResponseWriter, r *http.Request) {
	date := r.URL.Query().Get("date")
	var af content.AnswersFile
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&af); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request: " + err.Error()})
		return
	}
	manage.Mu.Lock()
	ill, err := s.load()
	if err == nil {
		if _, ok := ill.Day(date); !ok {
			err = fmt.Errorf("no such day")
		}
	}
	if err == nil {
		af.Date = date
		if prev, ok := ill.Answers[date]; ok {
			af.Generated, af.Source = prev.Generated, prev.Source
		} else if af.Source == "" {
			af.Source = "manual"
		}
		clean(&af, &ill.Config)
		err = ill.WriteAnswers(&af)
	}
	manage.Mu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.Logger.Printf("admin: saved answers/%s.xml", date)
	ill, _ = s.load()
	resp, _ := s.dayResponse(ill, date)
	writeJSON(w, http.StatusOK, resp)
}

type poolResponse struct {
	Question content.Question        `json:"question"`
	Answers  *content.AnswerQuestion `json:"answers"`
	Position int                     `json:"position"`
	Expected string                  `json:"expected"`
}

func (s *Server) poolResponse(ill *content.Illion, id string) (poolResponse, bool) {
	expected := expectedDates(ill, ill.Today(s.Now()), len(ill.Questions.Pool))
	for i, q := range ill.Questions.Pool {
		if q.ID != id {
			continue
		}
		resp := poolResponse{Question: q, Position: i + 1, Expected: expected[i]}
		if ill.PoolAnswers != nil {
			resp.Answers = ill.PoolAnswers.Question(id)
		}
		return resp, true
	}
	return poolResponse{}, false
}

func (s *Server) handlePool(w http.ResponseWriter, r *http.Request) {
	ill, err := s.load()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	resp, ok := s.poolResponse(ill, r.URL.Query().Get("id"))
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "that question isn't in the pool (it may have been scheduled)"})
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleSavePool writes one pool question's edited answers.
func (s *Server) handleSavePool(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	var aq content.AnswerQuestion
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&aq); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request: " + err.Error()})
		return
	}
	manage.Mu.Lock()
	ill, err := s.load()
	if err == nil {
		if _, ok := s.poolResponse(ill, id); !ok {
			err = fmt.Errorf("that question isn't in the pool any more")
		}
	}
	if err == nil {
		pa := ill.PoolAnswers
		if pa == nil {
			pa = &content.AnswersFile{Date: content.PoolDate, Source: "manual"}
		}
		aq.ID = id
		tmp := content.AnswersFile{Questions: []content.AnswerQuestion{aq}}
		clean(&tmp, &ill.Config)
		if existing := pa.Question(id); existing != nil {
			*existing = tmp.Questions[0]
		} else {
			pa.Questions = append(pa.Questions, tmp.Questions[0])
		}
		err = ill.WriteAnswers(pa)
	}
	manage.Mu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.Logger.Printf("admin: saved pool answers for %s", id)
	ill, _ = s.load()
	resp, _ := s.poolResponse(ill, id)
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleRemovePool(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	manage.Mu.Lock()
	defer manage.Mu.Unlock()
	ill, err := s.load()
	if err == nil {
		err = ill.RemoveFromPool(id)
	}
	if err == nil && ill.PoolAnswers != nil {
		pa := ill.PoolAnswers
		for i, aq := range pa.Questions {
			if aq.ID == id {
				pa.Questions = append(pa.Questions[:i], pa.Questions[i+1:]...)
				err = ill.WriteAnswers(pa)
				break
			}
		}
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.Logger.Printf("admin: removed %s from the pool", id)
	writeJSON(w, http.StatusOK, map[string]string{"removed": id})
}

type addRequest struct {
	Prompt     string `json:"prompt"`
	Hint       string `json:"hint"`
	Context    string `json:"context"`
	Candidates string `json:"candidates"` // one per line: Name | Wikipedia article | alias, alias
}

func (s *Server) handleAddQuestion(w http.ResponseWriter, r *http.Request) {
	var req addRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request"})
		return
	}
	q := content.Question{Prompt: strings.TrimSpace(req.Prompt), Hint: strings.TrimSpace(req.Hint),
		Candidates: manage.ParseCandidates(req.Candidates)}
	if c := strings.TrimSpace(req.Context); c != "" {
		q.Contexts = []string{c}
	}
	if q.Prompt == "" || len(q.Candidates) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "a question needs a prompt and at least one answer"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Minute)
	defer cancel()
	added, rep, err := manage.AddQuestions(ctx, s.Dir, []content.Question{q}, manage.Options{Wiki: s.Wiki, Now: s.Now(), Log: io.Discard})
	if err != nil && len(added) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.Logger.Printf("admin: added %s (%s)", added[0].ID, rep)
	out := map[string]any{"id": added[0].ID, "report": rep.String(), "warnings": rep.Warnings}
	if err != nil {
		out["error"] = "added, but filling answers failed: " + err.Error()
	}
	for _, d := range rep.Scheduled {
		for _, id := range d.Questions {
			if id == added[0].ID {
				out["date"] = d.Date
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleMaintain(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Minute)
	defer cancel()
	rep, err := manage.Maintain(ctx, s.Dir, manage.Options{Wiki: s.Wiki, Now: s.Now()})
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"report": rep.String(), "warnings": rep.Warnings})
}

type autofillRequest struct {
	Date    string `json:"date"` // a date, or "pool" with ID
	ID      string `json:"id"`
	Refresh bool   `json:"refresh"`
}

func (s *Server) handleAutofill(w http.ResponseWriter, r *http.Request) {
	if s.Wiki == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "fetching answers is switched off"})
		return
	}
	var req autofillRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Minute)
	defer cancel()
	manage.Mu.Lock()
	ill, err := s.load()
	var warnings []string
	if err == nil {
		opts := autofill.Options{Refresh: req.Refresh, Now: s.Now()}
		if req.Date == content.PoolDate {
			opts.Only = []string{req.ID}
			var res autofill.Result
			res, err = autofill.RunPool(ctx, ill, s.Wiki, opts)
			warnings = res.Warnings
		} else {
			opts.Dates = []string{req.Date}
			var results []autofill.Result
			results, err = autofill.Run(ctx, ill, s.Wiki, opts)
			for _, res := range results {
				warnings = append(warnings, res.Warnings...)
			}
		}
	}
	manage.Mu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	ill, _ = s.load()
	out := map[string]any{"warnings": warnings}
	if req.Date == content.PoolDate {
		out["pool"], _ = s.poolResponse(ill, req.ID)
	} else {
		out["day"], _ = s.dayResponse(ill, req.Date)
	}
	writeJSON(w, http.StatusOK, out)
}

// clean tidies what the page sent: trims text, drops empty rows, fills in
// and de-duplicates ids, and resets unknown tiers.
func clean(af *content.AnswersFile, cfg *content.Config) {
	common := cfg.Tiers[0].ID
	for _, t := range cfg.Tiers {
		if !t.Elite && t.MinRarity == 0 {
			common = t.ID
		}
	}
	for qi := range af.Questions {
		q := &af.Questions[qi]
		var answers []content.Answer
		ids := map[string]bool{}
		for _, a := range q.Answers {
			a.Name = strings.TrimSpace(a.Name)
			if a.Name == "" {
				continue
			}
			a.Note = strings.TrimSpace(a.Note)
			a.Aliases = cleanList(a.Aliases)
			if a.ID == "" {
				a.ID = content.Slugify(a.Name)
			}
			base, n := a.ID, 2
			for ids[a.ID] {
				a.ID = fmt.Sprintf("%s-%d", base, n)
				n++
			}
			ids[a.ID] = true
			if _, ok := cfg.TierByID(a.Tier); !ok {
				a.Tier = common
			}
			answers = append(answers, a)
		}
		q.Answers = answers
		var wrong []content.Wrong
		for _, wr := range q.Wrong {
			wr.Name = strings.TrimSpace(wr.Name)
			if wr.Name == "" {
				continue
			}
			wr.Reason = strings.TrimSpace(wr.Reason)
			wr.Aliases = cleanList(wr.Aliases)
			wrong = append(wrong, wr)
		}
		q.Wrong = wrong
	}
}

func cleanList(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		s = strings.TrimSpace(s)
		k := textnorm.Key(s)
		if s == "" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, s)
	}
	return out
}

// Schedule fills empty dates from today to today+ahead with pool questions
// (the `illion schedule` command).
func Schedule(ill *content.Illion, now time.Time, ahead, perDay int) ([]content.Scheduled, error) {
	if ahead <= 0 {
		ahead = 14
	}
	if perDay <= 0 {
		perDay = ill.QuestionsPerDay()
	}
	start, _ := time.Parse(content.DateLayout, ill.Today(now))
	var dates []string
	for i := 0; i <= ahead; i++ {
		dates = append(dates, start.AddDate(0, 0, i).Format(content.DateLayout))
	}
	return ill.SchedulePool(dates, perDay, true)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
