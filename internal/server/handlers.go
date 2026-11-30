package server

import (
	"context"
	"encoding/json"
	"html/template"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/content"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/game"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/match"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/store"
)

// ------------------------------------------------------------------ page

type pageData struct {
	Name       string
	Tagline    string
	LogoEmoji  string
	LogoImage  bool
	FontImport string
	Vars       template.CSS
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	ill, _ := s.snapshot()
	player(w, r)
	t := ill.Theme
	data := pageData{
		Name:      ill.Config.Name,
		Tagline:   ill.Config.Tagline,
		LogoEmoji: t.Logo.Emoji,
		LogoImage: t.Logo.Image != "",
		Vars:      template.CSS(cssVars(ill)),
	}
	if strings.HasPrefix(t.Fonts.Import, "https://") {
		data.FontImport = t.Fonts.Import
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.tmpl.Execute(w, data); err != nil {
		s.opts.Logger.Printf("index: %v", err)
	}
}

// cssVars turns theme.xml into CSS custom properties. Anything that isn't a
// plain hex colour / font list falls back to the default theme, so a typo in
// theme.xml can never inject CSS.
func cssVars(ill *content.Illion) string {
	def := content.DefaultTheme()
	t := ill.Theme
	var b strings.Builder
	palette := func(p, fallback content.Palette) {
		pf, ff := p.Fields(), fallback.Fields()
		for i, kv := range pf {
			v := kv[1]
			if !content.IsHexColor(v) {
				v = ff[i][1]
			}
			b.WriteString("--" + kv[0] + ":" + v + ";")
		}
	}
	font := func(v, fallback string) string {
		if content.IsFontStack(v) {
			return v
		}
		return fallback
	}
	b.WriteString(":root{")
	palette(t.Light, def.Light)
	b.WriteString("--font-heading:" + font(t.Fonts.Heading, def.Fonts.Heading) + ";")
	b.WriteString("--font-body:" + font(t.Fonts.Body, def.Fonts.Body) + ";")
	for _, tier := range ill.Config.Tiers {
		c := t.TierStyle(tier.ID).Color
		if !content.IsHexColor(c) {
			c = "#888888"
		}
		b.WriteString("--tier-" + tier.ID + ":" + c + ";")
	}
	b.WriteString("}@media (prefers-color-scheme: dark){:root{")
	palette(t.Dark, def.Dark)
	b.WriteString("}}")
	return b.String()
}

func (s *Server) handleLogo(w http.ResponseWriter, r *http.Request) {
	ill, _ := s.snapshot()
	img := ill.Theme.Logo.Image
	if img == "" || strings.Contains(img, "..") || filepath.IsAbs(img) {
		http.NotFound(w, r)
		return
	}
	http.ServeFile(w, r, filepath.Join(ill.Dir, img))
}

// ------------------------------------------------------------------- API

type tierJSON struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Points int    `json:"points"`
	Emoji  string `json:"emoji"`
	Elite  bool   `json:"elite"`
}

type questionJSON struct {
	ID         string  `json:"id"`
	Prompt     string  `json:"prompt"`
	Hint       string  `json:"hint,omitempty"`
	FromDate   string  `json:"fromDate,omitempty"`
	FromNumber int     `json:"fromNumber,omitempty"`
	Ended      bool    `json:"ended"`
	EndReason  string  `json:"endReason,omitempty"` // answered | attempts | timeout | skip
	Attempts   int     `json:"attempts"`
	Remaining  float64 `json:"remaining"` // seconds left on a started, timed question (-1 = not started)
}

type guessJSON struct {
	Question   string   `json:"question"`
	Outcome    string   `json:"outcome"` // match | wrong | nomatch | timeout | skip (+ ambiguous | duplicate, never stored)
	Input      string   `json:"input"`
	Display    string   `json:"display"`
	Corrected  bool     `json:"corrected"`
	Tier       string   `json:"tier,omitempty"`
	Points     int      `json:"points"`
	Note       string   `json:"note,omitempty"`
	Reason     string   `json:"reason,omitempty"`
	Candidates []string `json:"candidates,omitempty"`
}

type gameJSON struct {
	Name               string `json:"name"`
	Slug               string `json:"slug"`
	Tagline            string `json:"tagline"`
	URL                string `json:"url"`
	Hashtag            string `json:"hashtag,omitempty"`
	AnswersPerQuestion int    `json:"answersPerQuestion"`
	MaxAttempts        int    `json:"maxAttempts"` // 0 = unlimited
	TimeLimit          int    `json:"timeLimit"`
}

type dayJSON struct {
	Date        string         `json:"date"`
	Today       string         `json:"today"`
	Number      int            `json:"number"`
	Rerun       bool           `json:"rerun"`
	Game        gameJSON       `json:"game"`
	Tiers       []tierJSON     `json:"tiers"`
	MissEmoji   string         `json:"missEmoji"`
	Questions   []questionJSON `json:"questions"`
	Guesses     []guessJSON    `json:"guesses"`
	Finished    bool           `json:"finished"`
	Score       int            `json:"score"`
	MaxScore    int            `json:"maxScore"`
	PlayerData  bool           `json:"playerData"`
	Provisional bool           `json:"provisional"` // points may still change at midnight
	Settled     bool           `json:"settled"`     // points were recalculated from the day's final answers
}

// resolveDate picks the requested date (default today) and refuses the
// future, so nobody can peek at tomorrow's questions.
func (s *Server) resolveDate(w http.ResponseWriter, ill *content.Illion, raw string) (string, bool) {
	today := s.today(ill)
	date := raw
	if date == "" {
		date = today
	}
	if date > today || !ill.Playable(date) {
		latest := ""
		if dates := ill.PlayableDates(today); len(dates) > 0 {
			latest = dates[0]
		}
		writeJSON(w, http.StatusNotFound, map[string]string{
			"error":  "There's no puzzle for " + date + " (yet).",
			"latest": latest,
		})
		return "", false
	}
	return date, true
}

// questionState is how far a player is through one question.
type questionState struct {
	valid, attempts int
	ended           bool
	reason          string
}

func stateOf(guesses []store.Guess, qid string, rules content.Rules) questionState {
	var st questionState
	for _, g := range guesses {
		if g.Question != qid {
			continue
		}
		switch g.Outcome {
		case "match":
			st.valid++
			st.attempts++
		case "wrong", "nomatch":
			st.attempts++
		case "timeout", "skip":
			st.ended, st.reason = true, g.Outcome
		}
	}
	switch {
	case st.ended:
	case st.valid >= rules.AnswersPerQuestion:
		st.ended, st.reason = true, "answered"
	case rules.MaxAttempts > 0 && st.attempts >= rules.MaxAttempts:
		st.ended, st.reason = true, "attempts"
	}
	return st
}

func finished(day *game.Day, guesses []store.Guess, rules content.Rules) bool {
	for _, q := range day.Questions {
		if !stateOf(guesses, q.ID, rules).ended {
			return false
		}
	}
	return true
}

// scores decides what each answer to a question is worth for this date.
// Past days whose points settle at midnight use the final answer counts
// (cached - they can't change any more); otherwise the counts so far.
func (s *Server) scores(ctx context.Context, ill *content.Illion, tiers *game.Tiers, date string, q *game.Question) (map[string]game.Scored, error) {
	pd := ill.Config.Rarity.PlayerData
	settled := pd.SettlesAtMidnight() && date < s.today(ill)
	if settled {
		s.settledMu.Lock()
		cached, ok := s.settled[date][q.ID]
		fresh := s.settledFor == ill
		s.settledMu.Unlock()
		if ok && fresh {
			return cached, nil
		}
	}
	counts, total := map[string]int{}, 0
	if pd.Enabled {
		var err error
		if counts, total, err = s.store.Counts(ctx, date, q.ID); err != nil {
			return nil, err
		}
	}
	scored := tiers.Question(q.Answers, counts, total, pd)
	if settled {
		s.settledMu.Lock()
		if s.settledFor == ill {
			if s.settled[date] == nil {
				s.settled[date] = map[string]map[string]game.Scored{}
			}
			s.settled[date][q.ID] = scored
		}
		s.settledMu.Unlock()
	}
	return scored, nil
}

func (s *Server) handleDay(w http.ResponseWriter, r *http.Request) {
	ill, tiers := s.snapshot()
	pid := player(w, r)
	date, ok := s.resolveDate(w, ill, r.URL.Query().Get("date"))
	if !ok {
		return
	}
	day, err := s.day(ill, date)
	if err != nil {
		s.fail(w, err)
		return
	}
	out, err := s.dayPayload(r.Context(), ill, tiers, day, pid)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) dayPayload(ctx context.Context, ill *content.Illion, tiers *game.Tiers, day *game.Day, pid string) (dayJSON, error) {
	cfg := ill.Config
	rules := cfg.Rules
	today := s.today(ill)
	pd := cfg.Rarity.PlayerData
	out := dayJSON{
		Date: day.Date, Today: today, Number: day.Number, Rerun: day.Rerun,
		Game: gameJSON{
			Name: cfg.Name, Slug: ill.Slug(), Tagline: cfg.Tagline, URL: cfg.URL,
			Hashtag: ill.Theme.Share.Hashtag, AnswersPerQuestion: rules.AnswersPerQuestion,
			MaxAttempts: rules.MaxAttempts, TimeLimit: rules.TimeLimit,
		},
		MissEmoji:   ill.Theme.Share.Miss,
		PlayerData:  pd.Enabled,
		Settled:     pd.SettlesAtMidnight() && day.Date < today,
		Provisional: pd.SettlesAtMidnight() && day.Date == today,
		Guesses:     []guessJSON{},
	}
	best := 0
	for _, t := range cfg.Tiers {
		out.Tiers = append(out.Tiers, tierJSON{ID: t.ID, Label: t.Label, Points: t.Points, Emoji: ill.Theme.TierStyle(t.ID).Emoji, Elite: t.Elite})
		best = max(best, t.Points)
	}
	out.MaxScore = best * len(day.Questions) * rules.AnswersPerQuestion

	guesses, err := s.store.PlayerDay(ctx, pid, day.Date)
	if err != nil {
		return out, err
	}
	starts, err := s.store.Starts(ctx, pid, day.Date)
	if err != nil {
		return out, err
	}
	now := s.opts.Now()
	for _, q := range day.Questions {
		st := stateOf(guesses, q.ID, rules)
		qj := questionJSON{ID: q.ID, Prompt: q.Prompt, Hint: q.Hint, Ended: st.ended, EndReason: st.reason, Attempts: st.attempts, Remaining: -1}
		if q.FromDate != "" {
			qj.FromDate, qj.FromNumber = q.FromDate, ill.PuzzleNumber(q.FromDate)
		}
		if start, ok := starts[q.ID]; ok && rules.TimeLimit > 0 && !st.ended {
			qj.Remaining = max(0, deadline(start, rules.TimeLimit, st.attempts).Sub(now).Seconds()-timerSlack.Seconds())
		}
		out.Questions = append(out.Questions, qj)
	}
	for _, g := range guesses {
		q, _ := day.Question(g.Question)
		if out.Settled && g.Outcome == "match" && q != nil {
			scored, err := s.scores(ctx, ill, tiers, day.Date, q)
			if err != nil {
				return out, err
			}
			if sc, ok := scored[g.Answer]; ok {
				g.Tier, g.Points = sc.Tier.ID, sc.Tier.Points
			}
		}
		out.Guesses = append(out.Guesses, guessView(q, g))
		out.Score += g.Points
	}
	out.Finished = finished(day, guesses, rules)
	return out, nil
}

func guessView(q *game.Question, g store.Guess) guessJSON {
	v := guessJSON{Question: g.Question, Outcome: g.Outcome, Input: g.Input, Display: g.Display,
		Corrected: g.Corrected, Tier: g.Tier, Points: g.Points}
	if q == nil {
		return v
	}
	switch g.Outcome {
	case "match":
		if a, ok := q.Answer(g.Answer); ok {
			v.Note = a.Note
		}
	case "wrong":
		v.Reason = q.WrongReason(g.Answer)
	}
	return v
}

type dayListItem struct {
	Date   string `json:"date"`
	Number int    `json:"number"`
}

func (s *Server) handleDays(w http.ResponseWriter, r *http.Request) {
	ill, _ := s.snapshot()
	out := []dayListItem{}
	for _, d := range ill.PlayableDates(s.today(ill)) {
		out = append(out, dayListItem{Date: d, Number: ill.PuzzleNumber(d)})
	}
	writeJSON(w, http.StatusOK, out)
}

type questionRequest struct {
	Date     string `json:"date"`
	Question string `json:"question"`
}

// handleStart starts a question's timer (once) and says how long is left.
func (s *Server) handleStart(w http.ResponseWriter, r *http.Request) {
	ill, _ := s.snapshot()
	pid := player(w, r)
	var req questionRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request"})
		return
	}
	date, ok := s.resolveDate(w, ill, req.Date)
	if !ok {
		return
	}
	day, err := s.day(ill, date)
	if err != nil {
		s.fail(w, err)
		return
	}
	if _, ok := day.Question(req.Question); !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown question"})
		return
	}
	rules := ill.Config.Rules
	if rules.TimeLimit == 0 {
		writeJSON(w, http.StatusOK, map[string]float64{"remaining": -1})
		return
	}
	ctx := r.Context()
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.opts.Now()
	start, err := s.store.Start(ctx, pid, date, req.Question, now)
	if err != nil {
		s.fail(w, err)
		return
	}
	guesses, err := s.store.PlayerDay(ctx, pid, date)
	if err != nil {
		s.fail(w, err)
		return
	}
	st := stateOf(guesses, req.Question, rules)
	remaining := max(0, deadline(start, rules.TimeLimit, st.attempts).Sub(now).Seconds()-timerSlack.Seconds())
	writeJSON(w, http.StatusOK, map[string]float64{"remaining": remaining})
}

type guessRequest struct {
	Date     string `json:"date"`
	Question string `json:"question"`
	Input    string `json:"input"`
	TimedOut bool   `json:"timedOut"`
	GiveUp   bool   `json:"giveUp"`
}

type guessResponse struct {
	guessJSON
	TierLabel     string `json:"tierLabel,omitempty"`
	Attempts      int    `json:"attempts"`
	AttemptsLeft  int    `json:"attemptsLeft"` // -1 = unlimited
	AnswersLeft   int    `json:"answersLeft"`
	QuestionEnded bool   `json:"questionEnded"`
	EndReason     string `json:"endReason,omitempty"`
	Finished      bool   `json:"finished"`
	Score         int    `json:"score"`
}

func (s *Server) handleGuess(w http.ResponseWriter, r *http.Request) {
	ill, tiers := s.snapshot()
	pid := player(w, r)
	var req guessRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request"})
		return
	}
	date, ok := s.resolveDate(w, ill, req.Date)
	if !ok {
		return
	}
	day, err := s.day(ill, date)
	if err != nil {
		s.fail(w, err)
		return
	}
	q, ok := day.Question(req.Question)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown question"})
		return
	}
	input := strings.TrimSpace(req.Input)
	if utf8.RuneCountInString(input) > 100 {
		input = string([]rune(input)[:100])
	}
	if input == "" && !req.TimedOut && !req.GiveUp {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "type an answer"})
		return
	}

	// One guess at a time, so limits can't be raced.
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := r.Context()
	rules := ill.Config.Rules
	all, err := s.store.PlayerDay(ctx, pid, date)
	if err != nil {
		s.fail(w, err)
		return
	}
	st := stateOf(all, q.ID, rules)
	if st.ended {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "this question is over"})
		return
	}
	now := s.opts.Now()
	today := s.today(ill)
	g := store.Guess{Player: pid, Day: date, Question: q.ID, Input: input, Live: date == today, Created: now}
	resp := guessResponse{}

	timedOut := req.TimedOut
	if rules.TimeLimit > 0 && !timedOut {
		start, err := s.store.Start(ctx, pid, date, q.ID, now)
		if err != nil {
			s.fail(w, err)
			return
		}
		timedOut = now.After(deadline(start, rules.TimeLimit, st.attempts))
	}

	switch res := q.Match(input); {
	case timedOut:
		g.Outcome, g.Input = "timeout", ""
	case req.GiveUp:
		g.Outcome, g.Input = "skip", ""
	case res.Kind == match.Ambiguous:
		resp.Outcome, resp.Input = "ambiguous", input
		for _, c := range res.Candidates {
			resp.Candidates = append(resp.Candidates, c.Name)
		}
		s.fillProgress(&resp, day, all, q.ID, rules)
		writeJSON(w, http.StatusOK, resp)
		return
	case res.Kind == match.Match:
		for _, prev := range all {
			if prev.Question == q.ID && prev.Answer == res.Entry.ID {
				resp.Outcome, resp.Input, resp.Display = "duplicate", input, res.Entry.Name
				s.fillProgress(&resp, day, all, q.ID, rules)
				writeJSON(w, http.StatusOK, resp)
				return
			}
		}
		scored, err := s.scores(ctx, ill, tiers, date, q)
		if err != nil {
			s.fail(w, err)
			return
		}
		a, _ := q.Answer(res.Entry.ID)
		tier := scored[a.ID].Tier
		g.Outcome, g.Answer, g.Display, g.Corrected = "match", a.ID, a.Name, res.Corrected
		g.Tier, g.Points = tier.ID, tier.Points
		resp.TierLabel = tier.Label
	case res.Kind == match.Wrong:
		g.Outcome, g.Answer, g.Display, g.Corrected = "wrong", res.Entry.ID, res.Entry.Name, res.Corrected
	default:
		g.Outcome, g.Display = "nomatch", input
	}
	if err := s.store.Add(ctx, g); err != nil {
		s.fail(w, err)
		return
	}
	all = append(all, g)
	resp.guessJSON = guessView(q, g)
	s.fillProgress(&resp, day, all, q.ID, rules)
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) fillProgress(resp *guessResponse, day *game.Day, all []store.Guess, qid string, rules content.Rules) {
	st := stateOf(all, qid, rules)
	resp.Attempts = st.attempts
	resp.AttemptsLeft = -1
	if rules.MaxAttempts > 0 {
		resp.AttemptsLeft = max(0, rules.MaxAttempts-st.attempts)
	}
	resp.AnswersLeft = max(0, rules.AnswersPerQuestion-st.valid)
	resp.QuestionEnded, resp.EndReason = st.ended, st.reason
	resp.Finished = finished(day, all, rules)
	resp.Score = 0
	for _, x := range all {
		resp.Score += x.Points
	}
}

type revealAnswer struct {
	Name    string  `json:"name"`
	Tier    string  `json:"tier"`
	Points  int     `json:"points"`
	Note    string  `json:"note,omitempty"`
	Percent float64 `json:"percent"` // of players who answered this question
	Yours   bool    `json:"yours"`
}

type revealWrong struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

type revealQuestion struct {
	ID      string         `json:"id"`
	Prompt  string         `json:"prompt"`
	Players int            `json:"players"`
	Answers []revealAnswer `json:"answers"`
	Wrong   []revealWrong  `json:"wrong"`
}

// handleReveal shows every answer - only once you've finished the day (or
// the day is over), so it can't be used to cheat.
func (s *Server) handleReveal(w http.ResponseWriter, r *http.Request) {
	ill, tiers := s.snapshot()
	pid := player(w, r)
	date, ok := s.resolveDate(w, ill, r.URL.Query().Get("date"))
	if !ok {
		return
	}
	day, err := s.day(ill, date)
	if err != nil {
		s.fail(w, err)
		return
	}
	ctx := r.Context()
	mine, err := s.store.PlayerDay(ctx, pid, date)
	if err != nil {
		s.fail(w, err)
		return
	}
	if date == s.today(ill) && !finished(day, mine, ill.Config.Rules) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "finish today's puzzle first"})
		return
	}
	yours := map[string]bool{}
	for _, g := range mine {
		if g.Outcome == "match" {
			yours[g.Question+"/"+g.Answer] = true
		}
	}
	out := []revealQuestion{}
	for _, q := range day.Questions {
		counts, _, err := s.store.Counts(ctx, date, q.ID)
		if err != nil {
			s.fail(w, err)
			return
		}
		players, err := s.store.Players(ctx, date, q.ID)
		if err != nil {
			s.fail(w, err)
			return
		}
		scored, err := s.scores(ctx, ill, tiers, date, q)
		if err != nil {
			s.fail(w, err)
			return
		}
		rq := revealQuestion{ID: q.ID, Prompt: q.Prompt, Players: players, Answers: []revealAnswer{}, Wrong: []revealWrong{}}
		for _, a := range q.Answers {
			tier := scored[a.ID].Tier
			ra := revealAnswer{Name: a.Name, Tier: tier.ID, Points: tier.Points, Note: a.Note, Yours: yours[q.ID+"/"+a.ID]}
			if players > 0 {
				ra.Percent = 100 * float64(counts[a.ID]) / float64(players)
			}
			rq.Answers = append(rq.Answers, ra)
		}
		// Rarest (most points) first; within a tier, alphabetical.
		sort.SliceStable(rq.Answers, func(i, j int) bool {
			if rq.Answers[i].Points != rq.Answers[j].Points {
				return rq.Answers[i].Points > rq.Answers[j].Points
			}
			return rq.Answers[i].Name < rq.Answers[j].Name
		})
		for _, wr := range q.Wrong {
			rq.Wrong = append(rq.Wrong, revealWrong{Name: wr.Name, Reason: wr.Reason})
		}
		out = append(out, rq)
	}
	writeJSON(w, http.StatusOK, map[string]any{"date": date, "questions": out})
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	s.opts.Logger.Printf("error: %v", err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "something went wrong"})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
