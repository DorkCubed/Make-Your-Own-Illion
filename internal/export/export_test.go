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

func TestOneGameLivesAtTheRoot(t *testing.T) {
	root := t.TempDir()
	games := filepath.Join(root, "illions")
	if err := os.MkdirAll(games, 0o755); err != nil {
		t.Fatal(err)
	}
	// One game in the folder: no picker, the game itself at /.
	copyGame(t, "../../illions/brazillion", filepath.Join(games, "brazillion"))
	out := filepath.Join(root, "site")
	if _, err := All(games, out, Options{Through: "2026-12-01"}); err != nil {
		t.Fatal(err)
	}
	page, _ := os.ReadFile(filepath.Join(out, "index.html"))
	if !strings.Contains(string(page), `data-mode="static"`) || strings.Contains(string(page), "Daily rarity games") {
		t.Fatal("with one game, the site root should be the game itself, not a list")
	}
	if _, err := os.Stat(filepath.Join(out, "data", "game.json")); err != nil {
		t.Fatal("game data should be at the root")
	}
	redirect, _ := os.ReadFile(filepath.Join(out, "brazillion", "index.html"))
	if !strings.Contains(string(redirect), `url=../`) {
		t.Errorf("old /brazillion/ links should redirect to the root:\n%s", redirect)
	}

	// Two games: the picker comes back, each game in its own folder.
	copyGame(t, "../../illions/brazillion", filepath.Join(games, "other"))
	cfg := filepath.Join(games, "other", "illion.xml")
	raw, _ := os.ReadFile(cfg)
	os.WriteFile(cfg, []byte(strings.Replace(string(raw), `name="Brazillion"`, `name="Otherillion"`, 1)), 0o644)
	out2 := filepath.Join(root, "site2")
	if _, err := All(games, out2, Options{Through: "2026-12-01"}); err != nil {
		t.Fatal(err)
	}
	page, _ = os.ReadFile(filepath.Join(out2, "index.html"))
	if !strings.Contains(string(page), "Daily rarity games") {
		t.Error("with two games, the root should list them")
	}
	for _, slug := range []string{"brazillion", "otherillion"} {
		if _, err := os.Stat(filepath.Join(out2, slug, "data", "game.json")); err != nil {
			t.Errorf("missing %s/", slug)
		}
	}
}

func copyGame(t *testing.T, src, dst string) {
	t.Helper()
	filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		b, _ := os.ReadFile(p)
		return os.WriteFile(target, b, 0o644)
	})
}
