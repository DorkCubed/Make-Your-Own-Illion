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
	"testing"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/content"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/store"
)

// The sample illion doubles as a fixture: if it stops validating or
// playing, CI fails.
const sample = "../../illions/brazillion"

func newTestServer(t *testing.T, dir, today string) (*httptest.Server, *http.Client) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	srv, err := New(dir, st, Options{Today: today, Logger: log.New(io.Discard, "", 0)})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	jar, _ := cookiejar.New(nil)
	return ts, &http.Client{Jar: jar}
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

func guess(t *testing.T, c *http.Client, base, date, q, input string) (guessResponse, int) {
	t.Helper()
	body, _ := json.Marshal(guessRequest{Date: date, Question: q, Input: input})
	resp, err := c.Post(base+"/api/guess", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var g guessResponse
	_ = json.NewDecoder(resp.Body).Decode(&g)
	return g, resp.StatusCode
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
	ts, c := newTestServer(t, sample, "2026-11-30")

	var day dayJSON
	if code := getJSON(t, c, ts.URL+"/api/day", &day); code != 200 {
		t.Fatalf("GET /api/day = %d", code)
	}
	if day.Date != "2026-11-30" || day.Number != 1 || len(day.Questions) != 3 || day.Finished {
		t.Fatalf("day = %+v", day)
	}

	// The future is off limits.
	if code := getJSON(t, c, ts.URL+"/api/day?date=2026-12-01", nil); code != 404 {
		t.Errorf("tomorrow = %d, want 404", code)
	}
	// So is revealing today's answers before finishing.
	if code := getJSON(t, c, ts.URL+"/api/reveal", nil); code != 403 {
		t.Errorf("early reveal = %d, want 403", code)
	}

	// Ambiguous input doesn't use up the guess.
	g, _ := guess(t, c, ts.URL, "", "ballon-dor", "Ronaldo")
	if g.Outcome != "ambiguous" || len(g.Candidates) != 2 {
		t.Fatalf("Ronaldo = %+v", g)
	}
	g, _ = guess(t, c, ts.URL, "", "ballon-dor", "yashin")
	if g.Outcome != "match" || g.Display != "Lev Yashin" || g.Tier != "elite" || g.Points != 100 || !g.Corrected || g.Note == "" {
		t.Fatalf("yashin = %+v", g)
	}
	if _, code := guess(t, c, ts.URL, "", "ballon-dor", "Messi"); code != http.StatusConflict {
		t.Errorf("second guess = %d, want 409", code)
	}

	g, _ = guess(t, c, ts.URL, "", "wc-hosts", "Portugal")
	if g.Outcome != "wrong" || g.Reason == "" || g.Points != 0 {
		t.Fatalf("Portugal = %+v", g)
	}
	g, _ = guess(t, c, ts.URL, "", "final-2002", "Kleberson")
	if g.Outcome != "match" || !g.Finished || g.Score != 200 {
		t.Fatalf("Kleberson = %+v", g)
	}

	if code := getJSON(t, c, ts.URL+"/api/day", &day); code != 200 || !day.Finished || len(day.Guesses) != 3 {
		t.Fatalf("after playing: %d %+v", code, day)
	}

	var reveal struct {
		Questions []revealQuestion `json:"questions"`
	}
	if code := getJSON(t, c, ts.URL+"/api/reveal", &reveal); code != 200 {
		t.Fatalf("reveal = %d", code)
	}
	first := reveal.Questions[1].Answers[0]
	if first.Tier != "elite" {
		t.Errorf("reveal should list the rarest answers first, got %+v", first)
	}
	for _, a := range reveal.Questions[1].Answers {
		if a.Name == "Lev Yashin" && (!a.Yours || a.Percent != 100) {
			t.Errorf("Yashin in reveal = %+v", a)
		}
	}
}

func TestPlayerDataMovesTiers(t *testing.T) {
	// Copy the sample and switch the player-data toggle on with a low bar.
	dir := t.TempDir()
	copyDir(t, sample, dir)
	cfgPath := filepath.Join(dir, "illion.xml")
	raw, _ := os.ReadFile(cfgPath)
	cfg := strings.Replace(string(raw), `<playerData enabled="false" priorWeight="50" minPlayers="20"/>`,
		`<playerData enabled="true" priorWeight="5" minPlayers="3"/>`, 1)
	if cfg == string(raw) {
		t.Fatal("couldn't flip the playerData toggle in the sample")
	}
	os.WriteFile(cfgPath, []byte(cfg), 0o644)

	ts, _ := newTestServer(t, dir, "2026-11-30")
	// Ten different players all say George Weah (elite, 100 points)...
	var last guessResponse
	for i := 0; i < 10; i++ {
		jar, _ := cookiejar.New(nil)
		c := &http.Client{Jar: jar}
		last, _ = guess(t, c, ts.URL, "", "ballon-dor", "George Weah")
	}
	// ...so by now he's clearly not elite knowledge any more.
	if last.Tier == "elite" || last.Points >= 100 {
		t.Fatalf("after 10 players: %+v", last)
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
