// Package export writes an illion as a static website - plain files any
// static host can serve (GitHub Pages, Netlify, an S3 bucket). The browser
// runs the game itself with static/local.js.
//
// Compared with `illion serve` there is no player data, no "% of players",
// and the clock lives only in the browser. Answers for the exported days are
// readable by anyone who goes looking, so only days up to today are written:
// re-export daily (the GitHub Pages workflow does) to publish each new day.
package export

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/content"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/game"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/og"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/server"
)

// Options controls an export.
type Options struct {
	// Through is the last date to publish (default: today in each game's
	// timezone). Never export the future: anything exported can be read.
	Through string
	Now     time.Time
}

// Result says what was written for one game.
type Result struct {
	Name string
	Slug string
	Dir  string
	Days int
	Last string
}

type gameFile struct {
	Game      gameInfo  `json:"game"`
	Tiers     []tier    `json:"tiers"`
	MissEmoji string    `json:"missEmoji"`
	Timezone  string    `json:"timezone"`
	Days      []dayItem `json:"days"` // newest first
}

type gameInfo struct {
	Name               string `json:"name"`
	Slug               string `json:"slug"`
	Tagline            string `json:"tagline"`
	URL                string `json:"url"`
	Hashtag            string `json:"hashtag,omitempty"`
	AnswersPerQuestion int    `json:"answersPerQuestion"`
	MaxAttempts        int    `json:"maxAttempts"`
	TimeLimit          int    `json:"timeLimit"`
}

type tier struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Points int    `json:"points"`
	Emoji  string `json:"emoji"`
	Elite  bool   `json:"elite"`
}

type dayItem struct {
	Date   string `json:"date"`
	Number int    `json:"number"`
}

type dayFile struct {
	Date      string     `json:"date"`
	Number    int        `json:"number"`
	Rerun     bool       `json:"rerun"`
	Questions []question `json:"questions"`
}

type question struct {
	ID         string   `json:"id"`
	Prompt     string   `json:"prompt"`
	Hint       string   `json:"hint,omitempty"`
	FromDate   string   `json:"fromDate,omitempty"`
	FromNumber int      `json:"fromNumber,omitempty"`
	Answers    []answer `json:"answers"`
	Wrong      []wrong  `json:"wrong"`
}

type answer struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Aliases []string `json:"aliases,omitempty"`
	Tier    string   `json:"tier"`
	Note    string   `json:"note,omitempty"`
}

type wrong struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Aliases []string `json:"aliases,omitempty"`
	Reason  string   `json:"reason"`
}

// Game exports one illion into out.
func Game(ill *content.Illion, out string, opts Options) (Result, error) {
	if opts.Now.IsZero() {
		opts.Now = time.Now()
	}
	through := opts.Through
	if through == "" {
		through = ill.Today(opts.Now)
	}
	res := Result{Name: ill.Config.Name, Slug: ill.Slug(), Dir: out}
	// Start the day files from scratch so an earlier export with a later
	// --through can't leave future answers behind.
	if err := os.RemoveAll(filepath.Join(out, "data", "days")); err != nil {
		return res, err
	}
	if err := os.MkdirAll(filepath.Join(out, "data", "days"), 0o755); err != nil {
		return res, err
	}

	// The page, in static mode.
	var page bytes.Buffer
	if err := server.RenderPage(&page, ill, server.PageOptions{Mode: "static"}); err != nil {
		return res, err
	}
	if err := os.WriteFile(filepath.Join(out, "index.html"), page.Bytes(), 0o644); err != nil {
		return res, err
	}
	if err := copyFS(server.StaticFiles(), filepath.Join(out, "static")); err != nil {
		return res, err
	}
	if p := server.LogoPath(ill); p != "" {
		if err := copyFile(filepath.Join(ill.Dir, ill.Theme.Logo.Image), filepath.Join(out, filepath.FromSlash(p))); err != nil {
			return res, err
		}
	}
	if p := server.FaviconPath(ill); p != "" {
		src := ill.Theme.Logo.Favicon
		if src == "" {
			src = ill.Theme.Logo.Image
		}
		if err := copyFile(filepath.Join(ill.Dir, src), filepath.Join(out, filepath.FromSlash(p))); err != nil {
			return res, err
		}
	}
	png, err := og.Render(ill)
	if err != nil {
		return res, err
	}
	if err := os.WriteFile(filepath.Join(out, "og.png"), png, 0o644); err != nil {
		return res, err
	}

	// Game settings and one file per playable day up to `through`.
	cfg := ill.Config
	gf := gameFile{
		Game: gameInfo{Name: cfg.Name, Slug: ill.Slug(), Tagline: cfg.Tagline, URL: cfg.URL, Hashtag: ill.Theme.Share.Hashtag,
			AnswersPerQuestion: cfg.Rules.AnswersPerQuestion, MaxAttempts: cfg.Rules.MaxAttempts, TimeLimit: cfg.Rules.TimeLimit},
		MissEmoji: ill.Theme.Share.Miss,
		Timezone:  cfg.Timezone,
		Days:      []dayItem{},
	}
	for _, t := range cfg.Tiers {
		gf.Tiers = append(gf.Tiers, tier{ID: t.ID, Label: t.Label, Points: t.Points, Emoji: ill.Theme.TierStyle(t.ID).Emoji, Elite: t.Elite})
	}
	for _, date := range ill.PlayableDates(through) {
		p, err := ill.Puzzle(date)
		if err != nil {
			continue
		}
		df := dayFile{Date: date, Number: ill.PuzzleNumber(date), Rerun: p.Rerun}
		for _, pq := range p.Questions {
			q := question{ID: pq.ID, Prompt: pq.Question.Prompt, Hint: pq.Question.Hint, Answers: []answer{}, Wrong: []wrong{}}
			if pq.FromDate != "" {
				q.FromDate, q.FromNumber = pq.FromDate, ill.PuzzleNumber(pq.FromDate)
			}
			for _, a := range pq.Answers.Answers {
				q.Answers = append(q.Answers, answer{ID: a.ID, Name: a.Name, Aliases: a.Aliases, Tier: a.Tier, Note: a.Note})
			}
			for _, w := range pq.Answers.Wrong {
				q.Wrong = append(q.Wrong, wrong{ID: game.WrongID(w.Name), Name: w.Name, Aliases: w.Aliases, Reason: w.Reason})
			}
			df.Questions = append(df.Questions, q)
		}
		if err := writeJSON(filepath.Join(out, "data", "days", date+".json"), df); err != nil {
			return res, err
		}
		gf.Days = append(gf.Days, dayItem{Date: date, Number: df.Number})
		res.Days++
		if res.Last == "" {
			res.Last = date
		}
	}
	return res, writeJSON(filepath.Join(out, "data", "game.json"), gf)
}

// All exports every illion in root to out/<slug>/, plus an index page.
func All(root, out string, opts Options) ([]Result, error) {
	dirs, err := server.FindIllions(root)
	if err != nil {
		return nil, err
	}
	if len(dirs) == 0 {
		return nil, fmt.Errorf("no illions in %s", root)
	}
	if len(dirs) == 1 {
		// Just one game: put it at the root of the site - no list to pick
		// from. Its old /<name>/ address redirects there, so links keep working.
		ill, err := content.Load(dirs[0])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", dirs[0], err)
		}
		r, err := Game(ill, out, opts)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", dirs[0], err)
		}
		if err := writeRedirect(filepath.Join(out, ill.Slug()), "../"); err != nil {
			return nil, err
		}
		return []Result{r}, nil
	}
	var results []Result
	var games []server.HubGame
	for _, dir := range dirs {
		ill, err := content.Load(dir)
		if err != nil {
			return results, fmt.Errorf("%s: %w", dir, err)
		}
		r, err := Game(ill, filepath.Join(out, ill.Slug()), opts)
		if err != nil {
			return results, fmt.Errorf("%s: %w", dir, err)
		}
		results = append(results, r)
		games = append(games, server.HubEntry(ill))
	}
	var page bytes.Buffer
	if err := server.RenderHub(&page, games); err != nil {
		return results, err
	}
	return results, os.WriteFile(filepath.Join(out, "index.html"), page.Bytes(), 0o644)
}

func writeJSON(path string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o644)
}

func copyFS(src fs.FS, dst string) error {
	return fs.WalkDir(src, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		target := filepath.Join(dst, filepath.FromSlash(p))
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		in, err := src.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		return writeFrom(target, in)
	})
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return writeFrom(dst, in)
}

func writeFrom(dst string, r io.Reader) error {
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// writeRedirect puts an index.html in dir that sends visitors to target
// (relative), keeping any ?date= in the address.
func writeRedirect(dir, target string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	page := `<!doctype html><meta charset="utf-8"><title>Moved</title>
<meta http-equiv="refresh" content="0; url=` + target + `">
<script>location.replace(` + "`" + target + "${location.search}${location.hash}`" + `)</script>
<a href="` + target + `">This game has moved - continue</a>
`
	return os.WriteFile(filepath.Join(dir, "index.html"), []byte(page), 0o644)
}
