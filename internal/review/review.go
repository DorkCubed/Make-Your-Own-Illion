// Package review is a local web page for checking and editing the answers
// autofill drafted, instead of hand-editing XML. It only listens on
// localhost and writes straight into the illion folder.
package review

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/autofill"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/content"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/textnorm"
)

//go:embed review.html
var page []byte

// Server is the review app for one illion folder.
type Server struct {
	Dir    string
	Wiki   autofill.Wiki // nil disables the autofill buttons
	Now    func() time.Time
	Logger *log.Logger
	mu     sync.Mutex // one change at a time
}

// Handler is the HTTP entry point.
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
	mux.HandleFunc("GET /api/day", s.handleDay)
	mux.HandleFunc("POST /api/day", s.guard(s.handleSave))
	mux.HandleFunc("POST /api/autofill", s.guard(s.handleAutofill))
	mux.HandleFunc("POST /api/schedule", s.guard(s.handleSchedule))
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
		s.mu.Lock()
		defer s.mu.Unlock()
		h(w, r)
	}
}

func (s *Server) load() (*content.Illion, error) { return content.Load(s.Dir) }

type dayInfo struct {
	Date       string `json:"date"`
	Number     int    `json:"number"`
	Questions  int    `json:"questions"`
	HasAnswers bool   `json:"hasAnswers"`
	Answers    int    `json:"answers"`
	Unreviewed int    `json:"unreviewed"`
	Elite      int    `json:"elite"`
	Issues     int    `json:"issues"`
}

type issueJSON struct {
	Level string `json:"level"`
	File  string `json:"file"`
	Msg   string `json:"msg"`
}

func (s *Server) handleOverview(w http.ResponseWriter, _ *http.Request) {
	ill, err := s.load()
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"error": err.Error()})
		return
	}
	today := ill.Today(s.Now())
	issues := ill.Validate(today)
	perFile := map[string]int{}
	for _, i := range issues {
		perFile[i.File]++
	}
	days := []dayInfo{}
	for _, d := range ill.Questions.Days {
		di := dayInfo{Date: d.Date, Number: ill.PuzzleNumber(d.Date), Questions: len(d.Questions)}
		if af, ok := ill.Answers[d.Date]; ok {
			di.HasAnswers = true
			for _, q := range af.Questions {
				for _, a := range q.Answers {
					di.Answers++
					if !a.Reviewed && !a.Locked {
						di.Unreviewed++
					}
					if t, ok := ill.Config.TierByID(a.Tier); ok && t.Elite {
						di.Elite++
					}
				}
			}
		}
		di.Issues = perFile["answers/"+d.Date+".xml"]
		days = append(days, di)
	}
	sort.Slice(days, func(i, j int) bool { return days[i].Date > days[j].Date })
	out := []issueJSON{}
	for _, i := range issues {
		out = append(out, issueJSON{Level: i.Level.String(), File: i.File, Msg: i.Msg})
	}
	sources := []string{}
	for _, src := range ill.Config.Rarity.Sources {
		sources = append(sources, fmt.Sprintf("%s (weight %g)", src.Key(), src.Weight))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"name": ill.Config.Name, "today": today, "tiers": ill.Config.Tiers, "days": days,
		"pool": len(ill.Questions.Pool), "issues": out, "sources": sources,
		"canAutofill": s.Wiki != nil && !ill.Config.Rarity.Manual,
		"perDay":      ill.Config.Schedule.Questions,
	})
}

type dayResponse struct {
	Date      string               `json:"date"`
	Questions []content.Question   `json:"questions"`
	Answers   *content.AnswersFile `json:"answers"`
	Issues    []issueJSON          `json:"issues"`
}

func (s *Server) dayResponse(ill *content.Illion, date string) (dayResponse, bool) {
	day, ok := ill.Day(date)
	if !ok {
		return dayResponse{}, false
	}
	resp := dayResponse{Date: date, Questions: day.Questions, Answers: ill.Answers[date], Issues: []issueJSON{}}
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

// handleSave writes an edited answers file.
func (s *Server) handleSave(w http.ResponseWriter, r *http.Request) {
	date := r.URL.Query().Get("date")
	ill, err := s.load()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if _, ok := ill.Day(date); !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such day"})
		return
	}
	var af content.AnswersFile
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&af); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request: " + err.Error()})
		return
	}
	af.Date = date
	if prev, ok := ill.Answers[date]; ok {
		af.Generated, af.Source = prev.Generated, prev.Source
	} else if af.Source == "" {
		af.Source = "manual"
	}
	clean(&af, &ill.Config)
	if err := ill.WriteAnswers(&af); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	s.Logger.Printf("saved answers/%s.xml", date)
	if ill, err = s.load(); err != nil {
		writeJSON(w, http.StatusOK, map[string]string{"error": "saved, but the folder no longer loads: " + err.Error()})
		return
	}
	resp, _ := s.dayResponse(ill, date)
	writeJSON(w, http.StatusOK, resp)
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

type autofillRequest struct {
	Date    string `json:"date"`
	Refresh bool   `json:"refresh"`
}

func (s *Server) handleAutofill(w http.ResponseWriter, r *http.Request) {
	if s.Wiki == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "autofill is off"})
		return
	}
	var req autofillRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request"})
		return
	}
	ill, err := s.load()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Minute)
	defer cancel()
	results, err := autofill.Run(ctx, ill, s.Wiki, autofill.Options{Dates: []string{req.Date}, Refresh: req.Refresh, Now: s.Now()})
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	var warnings []string
	for _, res := range results {
		warnings = append(warnings, res.Warnings...)
	}
	ill, _ = s.load()
	resp, _ := s.dayResponse(ill, req.Date)
	writeJSON(w, http.StatusOK, map[string]any{"day": resp, "warnings": warnings})
}

type scheduleRequest struct {
	Ahead  int `json:"ahead"`
	PerDay int `json:"perDay"`
}

func (s *Server) handleSchedule(w http.ResponseWriter, r *http.Request) {
	var req scheduleRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request"})
		return
	}
	ill, err := s.load()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	done, err := Schedule(ill, s.Now(), req.Ahead, req.PerDay)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"scheduled": done})
}

// Schedule fills empty dates from today to today+ahead with pool questions.
func Schedule(ill *content.Illion, now time.Time, ahead, perDay int) ([]content.Scheduled, error) {
	if ahead <= 0 {
		ahead = 14
	}
	if perDay <= 0 {
		perDay = ill.Config.Schedule.Questions
	}
	if perDay <= 0 {
		perDay = typicalDay(ill)
	}
	today := ill.Today(now)
	start, _ := time.Parse(content.DateLayout, today)
	var dates []string
	for i := 0; i <= ahead; i++ {
		dates = append(dates, start.AddDate(0, 0, i).Format(content.DateLayout))
	}
	return ill.SchedulePool(dates, perDay)
}

func typicalDay(ill *content.Illion) int {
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

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
