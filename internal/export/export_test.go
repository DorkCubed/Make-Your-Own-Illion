package export

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/content"
)

func TestExportNeverPublishesTheFuture(t *testing.T) {
	ill, err := content.Load("../../illions/brazillion")
	if err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	// An earlier export that went further must not leave files behind.
	if _, err := Game(ill, out, Options{Through: "2026-12-05"}); err != nil {
		t.Fatal(err)
	}
	r, err := Game(ill, out, Options{Through: "2026-12-03"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Days != 4 || r.Last != "2026-12-03" {
		t.Fatalf("result = %+v", r)
	}
	entries, _ := os.ReadDir(filepath.Join(out, "data", "days"))
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if strings.Join(names, ",") != "2026-11-30.json,2026-12-01.json,2026-12-02.json,2026-12-03.json" {
		t.Fatalf("day files = %v", names)
	}

	var day dayFile
	raw, _ := os.ReadFile(filepath.Join(out, "data", "days", "2026-12-03.json"))
	if err := json.Unmarshal(raw, &day); err != nil {
		t.Fatal(err)
	}
	if !day.Rerun || len(day.Questions) != 3 || day.Questions[0].FromNumber == 0 {
		t.Errorf("2026-12-03 should be a rerun: %+v", day)
	}

	page, _ := os.ReadFile(filepath.Join(out, "index.html"))
	for _, want := range []string{`data-mode="static"`, `src="static/local.js"`, `href="static/style.css"`} {
		if !strings.Contains(string(page), want) {
			t.Errorf("index.html is missing %s", want)
		}
	}
	for _, f := range []string{"static/app.js", "static/local.js", "og.png", "data/game.json"} {
		if _, err := os.Stat(filepath.Join(out, f)); err != nil {
			t.Errorf("missing %s", f)
		}
	}
}
