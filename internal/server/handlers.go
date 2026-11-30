package server

import (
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
	ID     string `json:"id"`
	Prompt string `json:"prompt"`
	Hint   string `json:"hint,omitempty"`
}

type guessJSON struct {
	Question   string   `json:"question"`
	Outcome    string   `json:"outcome"`
	Input      string   `json:"input"`
	Display    string   `json:"display"`
	Corrected  bool     `json:"corrected"`
	Tier       string   `json:"tier,omitempty"`
	Points     int      `json:"points"`
	Note       string   `json:"note,omitempty"`
	Reason     string   `json:"reason,omitempty"`
	Candidates []string `json:"candidates,omitempty"`
}

type dayJSON struct {
	Date       string         `json:"date"`
	Today      string         `json:"today"`
	Number     int            `json:"number"`
	Game       gameJSON       `json:"game"`
	Tiers      []tierJSON     `json:"tiers"`
	MissEmoji  string         `json:"missEmoji"`
	Questions  []questionJSON `json:"questions"`
	Guesses    []guessJSON    `json:"guesses"`
	Finished   bool           `json:"finished"`
	Score      int            `json:"score"`
	MaxScore   int            `json:"maxScore"`
	PlayerData bool           `json:"playerData"`
}

type gameJSON struct {
	Name               string `json:"name"`
	Slug               string `json:"slug"`
	Tagline            string `json:"tagline"`
	URL                string `json:"url"`
	Hashtag            string `json:"hashtag,omitempty"`
	GuessesPerQuestion int    `json:"guessesPerQuestion"`
	TimeLimit          int    `json:"timeLimit"`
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
		writeJSON(w, http.StatusNotFound, map[string]string{
			"error":  "There's no puzzle for " + date + " (yet).",
			"latest": latestPlayable(ill, today),
		})
		return "", false
	}
	return date, true
}

func (s *Server) handleDay(w http.ResponseWriter, r *http.Request) {
	ill, _ := s.snapshot()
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
	guesses, err := s.store.PlayerDay(r.Context(), pid, date)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.dayPayload(ill, day, guesses))
}

func (s *Server) dayPayload(ill *content.Illion, day *game.Day, guesses []store.Guess) dayJSON {
	cfg := ill.Config
	out := dayJSON{
		Date: day.Date, Today: s.today(ill), Number: day.Number,
		Game: gameJSON{
			Name: cfg.Name, Slug: ill.Slug(), Tagline: cfg.Tagline, URL: cfg.URL,
			Hashtag: ill.Theme.Share.Hashtag, GuessesPerQuestion: cfg.Rules.GuessesPerQuestion,
			TimeLimit: cfg.Rules.TimeLimit,
		},
		MissEmoji:  ill.Theme.Share.Miss,
		PlayerData: cfg.Rarity.PlayerData.Enabled,
		Guesses:    []guessJSON{},
	}
	best := 0
	for _, t := range cfg.Tiers {
		out.Tiers = append(out.Tiers, tierJSON{ID: t.ID, Label: t.Label, Points: t.Points, Emoji: ill.Theme.TierStyle(t.ID).Emoji, Elite: t.Elite})
		best = max(best, t.Points)
	}
	for _, q := range day.Questions {
		out.Questions = append(out.Questions, questionJSON{ID: q.ID, Prompt: q.Prompt, Hint: q.Hint})
	}
	out.MaxScore = best * len(day.Questions) * cfg.Rules.GuessesPerQuestion
	for _, g := range guesses {
		out.Guesses = append(out.Guesses, guessView(day, g))
		out.Score += g.Points
	}
	out.Finished = finished(day, guesses, cfg.Rules.GuessesPerQuestion)
	return out
}

func guessView(day *game.Day, g store.Guess) guessJSON {
	v := guessJSON{Question: g.Question, Outcome: g.Outcome, Input: g.Input, Display: g.Display,
		Corrected: g.Corrected, Tier: g.Tier, Points: g.Points}
	q, ok := day.Question(g.Question)
	if !ok {
		return v
	}
	switch g.Outcome {
	case "match":
		if a, ok := q.Answer(g.Answer); ok {
			v.Note = a.Note
		}
	case "wrong":
		for _, w := range q.Wrong {
			if "wrong:"+content.Slugify(w.Name) == g.Answer {
				v.Reason = w.Reason
			}
		}
	}
	return v
}

func finished(day *game.Day, guesses []store.Guess, perQuestion int) bool {
	used := map[string]int{}
	for _, g := range guesses {
		used[g.Question]++
	}
	for _, q := range day.Questions {
		if used[q.ID] < perQuestion {
			return false
		}
	}
	return true
}

type dayListItem struct {
	Date   string `json:"date"`
	Number int    `json:"number"`
}

func (s *Server) handleDays(w http.ResponseWriter, r *http.Request) {
	ill, _ := s.snapshot()
	today := s.today(ill)
	dates := ill.Dates()
	sort.Sort(sort.Reverse(sort.StringSlice(dates)))
	out := []dayListItem{}
	for _, d := range dates {
		if d <= today && ill.Playable(d) {
			out = append(out, dayListItem{Date: d, Number: ill.PuzzleNumber(d)})
		}
	}
	writeJSON(w, http.StatusOK, out)
}

type guessRequest struct {
	Date     string `json:"date"`
	Question string `json:"question"`
	Input    string `json:"input"`
	TimedOut bool   `json:"timedOut"`
}

type guessResponse struct {
	guessJSON
	TierLabel   string `json:"tierLabel,omitempty"`
	GuessesLeft int    `json:"guessesLeft"`
	Finished    bool   `json:"finished"`
	Score       int    `json:"score"`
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
	if input == "" && !req.TimedOut {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "type an answer"})
		return
	}

	// One guess at a time, so the limit can't be raced.
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := r.Context()
	all, err := s.store.PlayerDay(ctx, pid, date)
	if err != nil {
		s.fail(w, err)
		return
	}
	perQ := ill.Config.Rules.GuessesPerQuestion
	var mine []store.Guess
	for _, g := range all {
		if g.Question == q.ID {
			mine = append(mine, g)
		}
	}
	if len(mine) >= perQ {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "no guesses left for this question"})
		return
	}

	g := store.Guess{Player: pid, Day: date, Question: q.ID, Input: input}
	resp := guessResponse{}
	switch res := q.Match(input); {
	case req.TimedOut:
		g.Outcome, g.Input = "timeout", ""
	case res.Kind == match.Ambiguous:
		resp.Outcome, resp.Input = "ambiguous", input
		for _, c := range res.Candidates {
			resp.Candidates = append(resp.Candidates, c.Name)
		}
		resp.GuessesLeft = perQ - len(mine)
		writeJSON(w, http.StatusOK, resp)
		return
	case res.Kind == match.Match:
		for _, prev := range mine {
			if prev.Answer == res.Entry.ID {
				resp.Outcome, resp.Input, resp.Display = "duplicate", input, res.Entry.Name
				resp.GuessesLeft = perQ - len(mine)
				writeJSON(w, http.StatusOK, resp)
				return
			}
		}
		a, _ := q.Answer(res.Entry.ID)
		counts, total := map[string]int{}, 0
		pd := ill.Config.Rarity.PlayerData
		if pd.Enabled {
			if counts, total, err = s.store.Counts(ctx, date, q.ID); err != nil {
				s.fail(w, err)
				return
			}
		}
		tier, _ := tiers.Effective(a, counts[a.ID], total, pd)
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
	resp.guessJSON = guessView(day, g)
	resp.GuessesLeft = perQ - len(mine) - 1
	resp.Finished = finished(day, all, perQ)
	for _, x := range all {
		resp.Score += x.Points
	}
	writeJSON(w, http.StatusOK, resp)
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
	if date == s.today(ill) && !finished(day, mine, ill.Config.Rules.GuessesPerQuestion) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "finish today's puzzle first"})
		return
	}
	yours := map[string]bool{}
	for _, g := range mine {
		if g.Outcome == "match" {
			yours[g.Question+"/"+g.Answer] = true
		}
	}
	pd := ill.Config.Rarity.PlayerData
	var out []revealQuestion
	for _, q := range day.Questions {
		counts, total, err := s.store.Counts(ctx, date, q.ID)
		if err != nil {
			s.fail(w, err)
			return
		}
		players, err := s.store.Players(ctx, date, q.ID)
		if err != nil {
			s.fail(w, err)
			return
		}
		rq := revealQuestion{ID: q.ID, Prompt: q.Prompt, Players: players, Answers: []revealAnswer{}, Wrong: []revealWrong{}}
		for _, a := range q.Answers {
			tier, _ := tiers.Effective(a, counts[a.ID], total, pd)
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
