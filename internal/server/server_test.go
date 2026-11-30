package server

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/content"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/store"
)

// The sample illion doubles as a fixture: if it stops validating or
// playing, CI fails.
const sample = "../../illions/brazillion"

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Add(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

type env struct {
	url   string
	clock *clock
	store *store.Store
}

func newEnv(t *testing.T, dir, today string, st *store.Store) *env {
	t.Helper()
	if st == nil {
		var err error
		if st, err = store.Open(":memory:"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { st.Close() })
	}
	clk := &clock{t: time.Date(2026, 11, 30, 15, 0, 0, 0, time.UTC)}
	srv, err := New(dir, st, Options{Today: today, Now: clk.Now, Logger: log.New(io.Discard, "", 0)})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return &env{url: ts.URL, clock: clk, store: st}
}

func client() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar}
}

func getJSON(t *testing.T, c *http.Client, url string, v any) int {
	t.Helper()
	resp, err := c.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if v != nil {
		_ = json.NewDecoder(resp.Body).Decode(v)
	}
	return resp.StatusCode
}

func post(t *testing.T, c *http.Client, url string, body, v any) int {
	t.Helper()
	raw, _ := json.Marshal(body)
	resp, err := c.Post(url, "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if v != nil {
		_ = json.NewDecoder(resp.Body).Decode(v)
	}
	return resp.StatusCode
}

func guess(t *testing.T, c *http.Client, e *env, req guessRequest) (guessResponse, int) {
	t.Helper()
	var g guessResponse
	code := post(t, c, e.url+"/api/guess", req, &g)
	return g, code
}

func TestSampleValidates(t *testing.T) {
	ill, err := content.Load(sample)
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range ill.Validate("2026-11-30") {
		if i.Level == content.Error {
			t.Error(i)
		}
	}
}

func TestPlayADay(t *testing.T) {
	e := newEnv(t, sample, "2026-11-30", nil)
	c := client()

	var day dayJSON
	if code := getJSON(t, c, e.url+"/api/day", &day); code != 200 {
		t.Fatalf("GET /api/day = %d", code)
	}
	if day.Date != "2026-11-30" || day.Number != 1 || len(day.Questions) != 3 || day.Finished || day.Game.MaxAttempts != 0 {
		t.Fatalf("day = %+v", day)
	}
	if code := getJSON(t, c, e.url+"/api/day?date=2026-12-01", nil); code != 404 {
		t.Errorf("tomorrow = %d, want 404", code)
	}
	if code := getJSON(t, c, e.url+"/api/reveal", nil); code != 403 {
		t.Errorf("early reveal = %d, want 403", code)
	}

	// Unlimited attempts: wrong and unknown answers don't end the question.
	g, _ := guess(t, c, e, guessRequest{Question: "wc-hosts", Input: "Portugal"})
	if g.Outcome != "wrong" || g.Reason == "" || g.QuestionEnded || g.AttemptsLeft != -1 {
		t.Fatalf("Portugal = %+v", g)
	}
	g, _ = guess(t, c, e, guessRequest{Question: "wc-hosts", Input: "Atlantis"})
	if g.Outcome != "nomatch" || g.QuestionEnded || g.Attempts != 2 {
		t.Fatalf("Atlantis = %+v", g)
	}
	g, _ = guess(t, c, e, guessRequest{Question: "wc-hosts", Input: "switzerlnd"})
	if g.Outcome != "match" || g.Tier != "elite" || !g.Corrected || !g.QuestionEnded || g.EndReason != "answered" {
		t.Fatalf("switzerlnd = %+v", g)
	}
	if _, code := guess(t, c, e, guessRequest{Question: "wc-hosts", Input: "Brazil"}); code != http.StatusConflict {
		t.Errorf("answering a finished question = %d, want 409", code)
	}

	// Ambiguous input is a question back, not an attempt.
	g, _ = guess(t, c, e, guessRequest{Question: "ballon-dor", Input: "Ronaldo"})
	if g.Outcome != "ambiguous" || len(g.Candidates) != 2 || g.Attempts != 0 {
		t.Fatalf("Ronaldo = %+v", g)
	}
	// Giving up ends a question with no points.
	g, _ = guess(t, c, e, guessRequest{Question: "ballon-dor", GiveUp: true})
	if g.Outcome != "skip" || !g.QuestionEnded || g.Points != 0 {
		t.Fatalf("give up = %+v", g)
	}
	g, _ = guess(t, c, e, guessRequest{Question: "final-2002", Input: "Kleberson"})
	if !g.Finished || g.Score != 200 {
		t.Fatalf("Kleberson = %+v", g)
	}

	var reveal struct {
		Questions []revealQuestion `json:"questions"`
	}
	if code := getJSON(t, c, e.url+"/api/reveal", &reveal); code != 200 {
		t.Fatalf("reveal = %d", code)
	}
	if reveal.Questions[0].Answers[0].Tier != "elite" {
		t.Errorf("reveal should list the rarest answers first, got %+v", reveal.Questions[0].Answers[0])
	}
}

func TestTimerIsServerSide(t *testing.T) {
	e := newEnv(t, sample, "2026-11-30", nil)
	c := client()
	var start map[string]float64
	post(t, c, e.url+"/api/start", questionRequest{Question: "wc-hosts"}, &start)
	if start["remaining"] != 30 {
		t.Fatalf("remaining = %v, want 30", start["remaining"])
	}

	// Reloading doesn't reset the clock.
	e.clock.Add(20 * time.Second)
	post(t, c, e.url+"/api/start", questionRequest{Question: "wc-hosts"}, &start)
	if start["remaining"] != 10 {
		t.Fatalf("after 20s remaining = %v, want 10", start["remaining"])
	}

	// A wrong answer at 20s is fine and buys a little network allowance.
	if g, _ := guess(t, c, e, guessRequest{Question: "wc-hosts", Input: "Atlantis"}); g.Outcome != "nomatch" {
		t.Fatalf("at 20s: %+v", g)
	}
	// 36s: past 30s, but within the slack for page/network delays.
	e.clock.Add(16 * time.Second)
	if g, _ := guess(t, c, e, guessRequest{Question: "wc-hosts", Input: "Atlantis II"}); g.Outcome != "nomatch" {
		t.Fatalf("at 36s: %+v", g)
	}
	// Way past the deadline: whatever is sent counts as time's up.
	e.clock.Add(30 * time.Second)
	g, _ := guess(t, c, e, guessRequest{Question: "wc-hosts", Input: "Brazil"})
	if g.Outcome != "timeout" || !g.QuestionEnded || g.Points != 0 {
		t.Fatalf("at 66s: %+v", g)
	}
}

func TestRerunDay(t *testing.T) {
	e := newEnv(t, sample, "2026-12-09", nil)
	c := client()
	var day dayJSON
	if code := getJSON(t, c, e.url+"/api/day", &day); code != 200 {
		t.Fatalf("GET /api/day = %d", code)
	}
	if !day.Rerun || len(day.Questions) != 3 || day.Number != 10 {
		t.Fatalf("rerun day = %+v", day)
	}
	for _, q := range day.Questions {
		if !strings.Contains(q.ID, "@") || q.FromDate == "" || q.FromNumber == 0 {
			t.Errorf("rerun question = %+v", q)
		}
	}
	// The same date always reruns the same questions.
	var again dayJSON
	getJSON(t, client(), e.url+"/api/day", &again)
	for i := range day.Questions {
		if day.Questions[i].ID != again.Questions[i].ID {
			t.Fatalf("rerun isn't repeatable: %v vs %v", day.Questions[i].ID, again.Questions[i].ID)
		}
	}
	// And it's playable.
	g, _ := guess(t, c, e, guessRequest{Question: day.Questions[0].ID, GiveUp: true})
	if g.Outcome != "skip" {
		t.Fatalf("give up on rerun = %+v", g)
	}
	// The archive lists rerun days too.
	var days []dayListItem
	getJSON(t, c, e.url+"/api/days", &days)
	if len(days) != 10 || days[0].Date != "2026-12-09" {
		t.Errorf("archive = %+v", days)
	}
}

func TestPlayerDataSettlesAtMidnight(t *testing.T) {
	dir := t.TempDir()
	copyDir(t, sample, dir)
	cfgPath := filepath.Join(dir, "illion.xml")
	raw, _ := os.ReadFile(cfgPath)
	cfg := strings.Replace(string(raw), `<playerData enabled="false" priorWeight="50" minPlayers="20" settle="midnight"/>`,
		`<playerData enabled="true" priorWeight="5" minPlayers="3" settle="midnight"/>`, 1)
	if cfg == string(raw) {
		t.Fatal("couldn't flip the playerData toggle in the sample")
	}
	os.WriteFile(cfgPath, []byte(cfg), 0o644)

	st, _ := store.Open(":memory:")
	defer st.Close()
	today := newEnv(t, dir, "2026-11-30", st)

	// Ten players all say George Weah (elite). Early players get elite
	// points; once enough people knew him he isn't elite any more.
	players := make([]*http.Client, 10)
	var first, last guessResponse
	for i := range players {
		players[i] = client()
		g, _ := guess(t, players[i], today, guessRequest{Question: "ballon-dor", Input: "George Weah"})
		if i == 0 {
			first = g
		}
		last = g
	}
	if first.Points != 100 || last.Points >= 100 {
		t.Fatalf("live points: first %d, last %d", first.Points, last.Points)
	}
	var d dayJSON
	getJSON(t, players[0], today.url+"/api/day", &d)
	if !d.Provisional || d.Settled {
		t.Errorf("today should be provisional: %+v", d)
	}

	// After midnight everyone is re-scored with the final counts.
	tomorrow := newEnv(t, dir, "2026-12-01", st)
	var a, b dayJSON
	getJSON(t, players[0], tomorrow.url+"/api/day?date=2026-11-30", &a)
	getJSON(t, players[9], tomorrow.url+"/api/day?date=2026-11-30", &b)
	if !a.Settled || a.Score != b.Score || a.Score != last.Points {
		t.Fatalf("settled scores: first player %d, last player %d (live last %d)", a.Score, b.Score, last.Points)
	}

	// Archive plays of a settled day don't count as player data.
	late := client()
	guess(t, late, tomorrow, guessRequest{Date: "2026-11-30", Question: "ballon-dor", Input: "Lev Yashin"})
	counts, _, _ := st.Counts(t.Context(), "2026-11-30", "ballon-dor")
	if counts["lev-yashin"] != 0 {
		t.Errorf("archive play counted as player data")
	}
}

func copyDir(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestHubServesSeveralGames(t *testing.T) {
	root := t.TempDir()
	copyDir(t, sample, filepath.Join(root, "brazillion"))
	copyDir(t, sample, filepath.Join(root, "other"))
	cfgPath := filepath.Join(root, "other", "illion.xml")
	raw, _ := os.ReadFile(cfgPath)
	cfg := strings.Replace(string(raw), `<illion name="Brazillion"`, `<illion name="Brasilhão"`, 1)
	cfg = strings.Replace(cfg, `</illion>`, `<ui lang="pt"><text key="play">Bora!</text></ui></illion>`, 1)
	os.WriteFile(cfgPath, []byte(cfg), 0o644)

	hub, err := NewHub(root, t.TempDir(), Options{Today: "2026-11-30", Logger: log.New(io.Discard, "", 0)})
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()
	ts := httptest.NewServer(hub.Handler())
	defer ts.Close()
	c := client()
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	body := func(path string) (int, string) {
		resp, err := c.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if code, page := body("/"); code != 200 || !strings.Contains(page, `href="brazillion/"`) || !strings.Contains(page, `href="brasilhao/"`) {
		t.Fatalf("index = %d\n%s", code, page)
	}
	if code, _ := body("/brasilhao"); code != http.StatusMovedPermanently {
		t.Errorf("/brasilhao = %d, want a redirect to the trailing-slash URL", code)
	}
	code, page := body("/brasilhao/")
	if code != 200 || !strings.Contains(page, `lang="pt"`) || !strings.Contains(page, "Bora!") || !strings.Contains(page, "Como jogar") {
		t.Fatalf("Portuguese game page = %d", code)
	}
	if !strings.Contains(page, `content="http://`+strings.TrimPrefix(ts.URL, "http://")+`/brasilhao/og.png"`) {
		t.Errorf("og:image should be an absolute URL under the game's prefix")
	}
	var day dayJSON
	if code := getJSON(t, c, ts.URL+"/brazillion/api/day", &day); code != 200 || day.Game.Name != "Brazillion" {
		t.Fatalf("brazillion api = %d %+v", code, day.Game)
	}
	if code, png := body("/brazillion/og.png"); code != 200 || !strings.HasPrefix(png, "\x89PNG") {
		t.Errorf("og.png = %d", code)
	}
}

func TestHubWithOneGameServesItAtTheRoot(t *testing.T) {
	root := t.TempDir()
	copyDir(t, sample, filepath.Join(root, "brazillion"))
	hub, err := NewHub(root, t.TempDir(), Options{Today: "2026-11-30", Logger: log.New(io.Discard, "", 0)})
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()
	ts := httptest.NewServer(hub.Handler())
	defer ts.Close()
	c := client()
	var day dayJSON
	if code := getJSON(t, c, ts.URL+"/api/day", &day); code != 200 || day.Game.Name != "Brazillion" {
		t.Fatalf("one game should be served at /: %d", code)
	}
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := c.Get(ts.URL + "/brazillion/?date=2026-11-30")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMovedPermanently || resp.Header.Get("Location") != "/?date=2026-11-30" {
		t.Errorf("/brazillion/ = %d -> %q", resp.StatusCode, resp.Header.Get("Location"))
	}
}
