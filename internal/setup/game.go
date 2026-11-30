package setup

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/content"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/scaffold"
)

// Game is what setup asks about a game.
type Game struct {
	Name      string
	Tagline   string
	Emoji     string
	Favicon   string // path to an image file to copy in, or "" for the emoji
	PerDay    int
	TimeLimit int
	Timezone  string
	Lang      string // interface language
	Wiki      string // Wikipedia language for rarity, e.g. "en"
	URL       string
}

// ReadGame reads a game's current settings.
func ReadGame(dir string) (Game, error) {
	ill, err := content.Load(dir)
	if err != nil {
		return Game{}, err
	}
	c := ill.Config
	g := Game{
		Name: c.Name, Tagline: c.Tagline, Emoji: ill.Theme.Logo.Emoji, Favicon: ill.Theme.Logo.Favicon,
		PerDay: ill.QuestionsPerDay(), TimeLimit: c.Rules.TimeLimit, Timezone: c.Timezone, Lang: c.UI.Lang,
		Wiki: strings.TrimSuffix(c.PrimaryProject(), ".wikipedia"), URL: c.URL,
	}
	return g, nil
}

// ApplyGame writes settings into a game's illion.xml and theme.xml, keeping
// everything else (and every comment) as it was.
func ApplyGame(dir string, g Game) error {
	cfgPath := filepath.Join(dir, content.ConfigFile)
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		return err
	}
	edits := []struct{ elem, attr, value string }{
		{"illion", "name", g.Name},
		{"illion", "tagline", g.Tagline},
		{"illion", "timezone", g.Timezone},
		{"illion", "url", g.URL},
		{"rules", "timeLimit", strconv.Itoa(g.TimeLimit)},
		{"schedule", "questions", strconv.Itoa(g.PerDay)},
		{"ui", "lang", g.Lang},
	}
	for _, e := range edits {
		if e.elem == "illion" {
			raw, _, err = SetAttr(raw, e.elem, e.attr, e.value)
		} else {
			raw, err = SetOrInsert(raw, "illion", e.elem, e.attr, e.value)
		}
		if err != nil {
			return err
		}
	}
	if g.Wiki != "" && GetAttr(raw, "source", "kind") == "pageviews" {
		if raw, _, err = SetAttr(raw, "source", "project", g.Wiki+".wikipedia"); err != nil {
			return err
		}
	}
	if err := os.WriteFile(cfgPath, raw, 0o644); err != nil {
		return err
	}

	themePath := filepath.Join(dir, content.ThemeFile)
	theme, err := os.ReadFile(themePath)
	if err != nil {
		return err
	}
	favicon := ""
	if g.Favicon != "" {
		if favicon, err = copyFavicon(dir, g.Favicon); err != nil {
			return err
		}
	}
	if theme, err = SetOrInsert(theme, "theme", "logo", "emoji", g.Emoji); err != nil {
		return err
	}
	if theme, _, err = SetAttr(theme, "logo", "favicon", favicon); err != nil {
		return err
	}
	return os.WriteFile(themePath, theme, 0o644)
}

// copyFavicon brings an icon file into the game folder (unless it's already
// there) and returns its name relative to the folder.
func copyFavicon(dir, src string) (string, error) {
	ext := strings.ToLower(filepath.Ext(src))
	if ext != ".png" && ext != ".ico" && ext != ".svg" {
		return "", fmt.Errorf("the favicon should be a .png, .ico or .svg file")
	}
	if !filepath.IsAbs(src) {
		if _, err := os.Stat(filepath.Join(dir, src)); err == nil {
			return filepath.ToSlash(src), nil // already in the game folder
		}
	}
	in, err := os.Open(src)
	if err != nil {
		return "", fmt.Errorf("favicon: %w", err)
	}
	defer in.Close()
	name := "favicon" + ext
	out, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		return "", err
	}
	defer out.Close()
	if _, err := io.Copy(out, in); err != nil {
		return "", err
	}
	return name, nil
}

// NewGame makes a new game folder from the scaffold and applies settings.
func NewGame(gamesDir string, g Game, now time.Time) (string, error) {
	dir := filepath.Join(gamesDir, content.Slugify(g.Name))
	if err := scaffold.Create(dir, g.Name, now); err != nil {
		return "", err
	}
	return dir, ApplyGame(dir, g)
}

// LocalTimezone guesses this machine's IANA timezone name.
func LocalTimezone() string {
	candidates := []string{os.Getenv("TZ")}
	if b, err := os.ReadFile("/etc/timezone"); err == nil {
		candidates = append(candidates, strings.TrimSpace(string(b)))
	}
	if target, err := os.Readlink("/etc/localtime"); err == nil {
		if i := strings.Index(target, "zoneinfo/"); i >= 0 {
			candidates = append(candidates, target[i+len("zoneinfo/"):])
		}
	}
	for _, c := range candidates {
		if c == "" || c == "Local" {
			continue
		}
		if _, err := time.LoadLocation(c); err == nil {
			return c
		}
	}
	return "UTC"
}
