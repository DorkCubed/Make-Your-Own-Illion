package setup

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/content"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/site"
)

func copyTree(t *testing.T, src, dst string) {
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

// wizard runs setup against a temp copy of the sample with scripted answers.
func wizard(t *testing.T, root string, answers ...string) (*Wizard, *bytes.Buffer) {
	out := &bytes.Buffer{}
	w := NewWizard(NewPrompter(strings.NewReader(strings.Join(answers, "\n")+"\n"), out), filepath.Join(root, "data"))
	w.GamesDir = filepath.Join(root, "illions")
	w.Now = func() time.Time { return time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC) }
	w.GitRemote = func() string { return "git@github.com:someone/my-games.git" }
	w.LookupHost = func(string) ([]string, error) { return []string{"203.0.113.5"}, nil }
	w.LocalIPs = func() []string { return []string{"203.0.113.5", "10.0.0.2"} }
	w.RunGH = nil
	return w, out
}

func setupRoot(t *testing.T) string {
	root := t.TempDir()
	copyTree(t, "../../illions/brazillion", filepath.Join(root, "illions", "brazillion"))
	return root
}

func TestDefaultsGiveBrazillionOnPages(t *testing.T) {
	root := setupRoot(t)
	w, out := wizard(t, root, "", "", "", "")
	res, err := w.Run(context.Background())
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if res.Site.Hosting.Mode != site.Pages || res.Password == "" {
		t.Fatalf("site = %+v", res.Site)
	}
	ill, err := content.Load(filepath.Join(root, "illions", "brazillion"))
	if err != nil {
		t.Fatal(err)
	}
	if ill.Config.URL != "https://someone.github.io/my-games/brazillion/" || ill.Config.Name != "Brazillion" {
		t.Errorf("url = %q", ill.Config.URL)
	}
	if !strings.Contains(out.String(), "drawbacks") {
		t.Error("the Pages drawbacks weren't explained")
	}
	if _, err := site.Load(filepath.Join(root, "data")); err != nil {
		t.Fatal(err)
	}
}

func TestHTTPSAndEditGame(t *testing.T) {
	root := setupRoot(t)
	w, out := wizard(t, root,
		"3",                // automatic HTTPS
		"Play.Example.com", // domain
		"",                 // DNS ready
		"",                 // no email
		"y",                // agree to Let's Encrypt
		"y",                // change Brazillion's settings (the only game, so no "which game?")
		"Futebolllion", "Quiz!", "🥅", "emoji", "4", "0", "Europe/Lisbon", "pt", "pt",
		"n", // no git push
	)
	res, err := w.Run(context.Background())
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if res.Site.Hosting.Mode != site.HTTPS || res.Site.Hosting.Domain != "play.example.com" {
		t.Fatalf("hosting = %+v", res.Site.Hosting)
	}
	if !strings.Contains(out.String(), "That's this machine") {
		t.Errorf("DNS check output:\n%s", out)
	}
	ill, err := content.Load(filepath.Join(root, "illions", "brazillion"))
	if err != nil {
		t.Fatal(err)
	}
	c := ill.Config
	if c.Name != "Futebolllion" || c.Rules.TimeLimit != 0 || c.Schedule.Questions != 4 || c.Timezone != "Europe/Lisbon" ||
		c.UI.Lang != "pt" || c.PrimaryProject() != "pt.wikipedia" || c.URL != "https://play.example.com/" || ill.Theme.Logo.Emoji != "🥅" {
		t.Fatalf("config = %+v", c)
	}
	if issues := ill.Validate("2026-11-30"); content.HasErrors(issues) {
		t.Errorf("edited game doesn't validate: %v", issues)
	}
	raw, _ := os.ReadFile(filepath.Join(root, "illions", "brazillion", "illion.xml"))
	if !strings.Contains(string(raw), "Brazillion - a sample illion about football.") {
		t.Error("comments were lost")
	}
}

func TestSecondRunMakesANewGame(t *testing.T) {
	root := setupRoot(t)
	w, _ := wizard(t, root, "2", "8099", "n", "", "n") // proxy on :8099, Brazillion as is, no push
	if _, err := w.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	w, out := wizard(t, root, "2", // make a new illion
		"Planetillion", "Space!", "🪐", "emoji", "2", "45", "UTC", "en", "en", "https://planets.example/")
	res, err := w.Run(context.Background())
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if res.Created == "" || res.Site.Hosting.Addr != "127.0.0.1:8099" {
		t.Fatalf("res = %+v", res)
	}
	ill, err := content.Load(res.Created)
	if err != nil {
		t.Fatal(err)
	}
	if ill.Config.Name != "Planetillion" || ill.Config.Schedule.Questions != 2 || ill.Config.Rules.TimeLimit != 45 {
		t.Fatalf("new game = %+v", ill.Config)
	}
	if !strings.Contains(out.String(), "2 games") {
		t.Errorf("should mention the hub:\n%s", out)
	}
}

func TestSelfHostedMarker(t *testing.T) {
	root := setupRoot(t)
	marker := filepath.Join(root, SelfHostedMarker)
	w, _ := wizard(t, root, "2", "8080", "n", "", "n") // proxy
	if _, err := w.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("self-hosting should tell the Pages workflow to stand down")
	}
	w, _ = wizard(t, root, "1", "1", "", "") // edit setup -> Pages
	if _, err := w.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("switching to Pages should remove the marker")
	}
}

func TestOneGameIsntAChoice(t *testing.T) {
	root := setupRoot(t)
	w, out := wizard(t, root, "", "", "")
	if _, err := w.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "Which game") {
		t.Errorf("with one game, setup shouldn't ask which:\n%s", out)
	}
	if !strings.Contains(out.String(), "Your game is ⚽ Brazillion") {
		t.Errorf("should say which game it's using:\n%s", out)
	}
}

func TestNoGamesMakesOne(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "illions"), 0o755)
	w, out := wizard(t, root, "", // Pages
		"Quizillion", "", "", "", "", "", "UTC", "", "")
	res, err := w.Run(context.Background())
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if res.Created == "" || strings.Contains(out.String(), "Which game") {
		t.Fatalf("should have made a game without asking which: %+v\n%s", res, out)
	}
}
