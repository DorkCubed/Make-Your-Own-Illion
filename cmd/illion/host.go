package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/app"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/content"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/manage"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/server"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/service"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/setup"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/site"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/wiki"
)

// dataFlag adds --data, which overrides ILLION_DATA (default ./data).
func dataFlag(fs *flag.FlagSet) {
	fs.Func("data", "folder for site settings, databases and logs (default $ILLION_DATA or ./data)", func(v string) error {
		return os.Setenv("ILLION_DATA", v)
	})
}

func interactive() bool {
	info, err := os.Stdin.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// cmdDefault: the first run goes to setup; after that, start.
func cmdDefault() error {
	if _, err := site.Load(site.DataDir()); errors.Is(err, site.ErrNotSetUp) {
		if !interactive() {
			fmt.Print(usage)
			return errors.New("not set up yet - run `illion setup` in a terminal")
		}
		fmt.Println("illion isn't set up yet, so let's do that first.")
		return cmdSetup(nil)
	}
	return cmdStart(nil)
}

func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

// wikiClient uses ILLION_CONTACT for Wikimedia's User-Agent policy.
func wikiClient() *wiki.Client {
	c := wiki.NewClient(os.Getenv("ILLION_CONTACT"), filepath.Join(site.DataDir(), "wikimedia-cache"))
	return c
}

func cmdSetup(args []string) error {
	fs := flag.NewFlagSet("setup", flag.ExitOnError)
	dataFlag(fs)
	fs.Parse(args)
	ctx, stop := signalContext()
	defer stop()
	p := setup.NewPrompter(os.Stdin, os.Stdout)
	w := setup.NewWizard(p, site.DataDir())
	w.Wiki = wikiClient()
	res, err := w.Run(ctx)
	if err != nil {
		return err
	}
	s := res.Site
	fmt.Println()
	fmt.Println("── All set ──")
	fmt.Printf("Settings saved in %s (keep it private - it holds the admin secrets).\n", s.Path())
	if res.Password != "" {
		fmt.Println()
		fmt.Println("Your admin page (bookmark it - it's the only way in):")
		fmt.Printf("  %s\n", adminURL(s))
		fmt.Printf("  password: %s\n", res.Password)
		fmt.Println("This password is shown only once. Lost it? Run `illion setup` and choose a new one.")
	}
	fmt.Println()
	fmt.Println("API keys (for custom rarity sources, see examples/rarity) go in environment variables,")
	fmt.Println("never in files in the repo. On a server installed as a service: /etc/illion/env.")
	switch s.Hosting.Mode {
	case site.Pages:
		fmt.Println()
		fmt.Println("Next: commit and push (git add -A && git commit -m \"Set up illion\" && git push).")
		fmt.Println("`illion start` runs a local preview with the admin page, to add and check questions;")
		fmt.Println("commit and push your changes to publish them.")
	default:
		fmt.Println()
		fmt.Println("Next: `illion start` - or, on a Linux server, build a binary and install it as a service:")
		fmt.Println("  go build -o illion ./cmd/illion && sudo ./illion service install")
	}
	if interactive() && setup.NewPrompter(os.Stdin, os.Stdout).YesNo("\nStart illion now?", s.Hosting.Mode != site.HTTPS) {
		return cmdStart(nil)
	}
	return nil
}

func adminURL(s *site.Site) string {
	switch s.Hosting.Mode {
	case site.HTTPS:
		return "https://" + s.Hosting.Domain + "/" + s.Admin.Path + "/"
	default:
		host := s.Hosting.Addr
		if strings.HasPrefix(host, "0.0.0.0:") {
			host = "<this machine>" + strings.TrimPrefix(host, "0.0.0.0")
		}
		return "http://" + host + "/" + s.Admin.Path + "/  (or through your proxy's address)"
	}
}

func cmdStart(args []string) error {
	fs := flag.NewFlagSet("start", flag.ExitOnError)
	today := fs.String("today", "", "pin today to a date (YYYY-MM-DD) - for previews")
	dataFlag(fs)
	fs.Parse(args)
	h, err := app.Build(site.DataDir(), app.Options{Today: *today})
	if errors.Is(err, site.ErrNotSetUp) && interactive() {
		fmt.Println("illion isn't set up yet, so let's do that first.")
		return cmdSetup(nil)
	}
	if err != nil {
		return err
	}
	defer h.Close()
	ctx, stop := signalContext()
	defer stop()
	return h.Run(ctx)
}

func cmdService(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: illion service install|uninstall|status")
	}
	switch args[0] {
	case "install":
		return service.Install(os.Stdout, site.DataDir())
	case "uninstall", "remove":
		return service.Uninstall(os.Stdout)
	case "status":
		return service.Status(os.Stdout)
	}
	return fmt.Errorf("unknown: illion service %s", args[0])
}

// gameDir finds the game a command is about: --dir, --game, or the only game.
func gameDir(dir, game string) (string, error) {
	if dir != "" {
		return dir, nil
	}
	gamesDir := "illions"
	if s, err := site.Load(site.DataDir()); err == nil {
		gamesDir = s.Games.Dir
	}
	dirs, err := server.FindIllions(gamesDir)
	if err != nil || len(dirs) == 0 {
		return "", fmt.Errorf("no games in %s - run `illion setup`, or pass --dir", gamesDir)
	}
	if game != "" {
		for _, d := range dirs {
			if filepath.Base(d) == game || content.Slugify(game) == filepath.Base(d) {
				return d, nil
			}
		}
		return "", fmt.Errorf("no game %q in %s", game, gamesDir)
	}
	if len(dirs) > 1 {
		var names []string
		for _, d := range dirs {
			names = append(names, filepath.Base(d))
		}
		return "", fmt.Errorf("which game? pass --game (%s)", strings.Join(names, ", "))
	}
	return dirs[0], nil
}

func cmdQuestions(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: illion questions add|list")
	}
	sub, args := args[0], args[1:]
	fs := flag.NewFlagSet("questions "+sub, flag.ExitOnError)
	dir := fs.String("dir", "", "illion folder (default: your game)")
	game := fs.String("game", "", "which game, when there are several")
	prompt := fs.String("prompt", "", "the question (skip to be asked interactively)")
	hint := fs.String("hint", "", "optional hint shown under the question")
	topic := fs.String("context", "", "optional Wikipedia article about the whole question (for clickstream)")
	answers := fs.String("answers", "", `valid answers separated by ";" - each "Name | Wikipedia article | alias, alias"`)
	noFill := fs.Bool("no-fill", false, "don't look answers up now (the server will)")
	fs.Parse(args)
	d, err := gameDir(*dir, *game)
	if err != nil {
		return err
	}
	switch sub {
	case "list":
		return listPool(d)
	case "add":
	default:
		return fmt.Errorf("unknown: illion questions %s", sub)
	}

	q := content.Question{Prompt: *prompt, Hint: *hint, Candidates: manage.ParseCandidates(*answers)}
	if *topic != "" {
		q.Contexts = []string{*topic}
	}
	if q.Prompt == "" {
		if !interactive() {
			return errors.New("pass --prompt and --answers, or run it in a terminal")
		}
		q = askQuestion()
	}
	if q.Prompt == "" || len(q.Candidates) == 0 {
		return errors.New("a question needs a prompt and at least one answer")
	}
	opts := manage.Options{Log: os.Stdout}
	ill, err := content.Load(d)
	if err != nil {
		return err
	}
	if !*noFill && !ill.Config.Rarity.Manual {
		opts.Wiki = wikiClient()
		fmt.Println("Looking the answers up…")
	}
	ctx, stop := signalContext()
	defer stop()
	added, rep, err := manage.AddQuestions(ctx, d, []content.Question{q}, opts)
	for _, a := range added {
		fmt.Printf("✓ Added %q to the bottom of the pool (id %s).\n", a.Prompt, a.ID)
	}
	if len(rep.Filled) > 0 || len(rep.Scheduled) > 0 {
		fmt.Printf("  %s\n", rep)
	}
	for _, w := range rep.Warnings {
		fmt.Printf("  warning: %s\n", w)
	}
	if err != nil {
		return err
	}
	fmt.Println("Nothing else to do - it'll be played after the questions already waiting.")
	return nil
}

func askQuestion() content.Question {
	p := setup.NewPrompter(os.Stdin, os.Stdout)
	q := content.Question{}
	q.Prompt = p.Ask("Question (e.g. Name a Pixar film)", "")
	q.Hint = p.Ask("Hint shown under it (optional)", "")
	if c := p.Ask("Wikipedia article about the whole topic (optional)", ""); c != "" {
		q.Contexts = []string{c}
	}
	fmt.Println("Valid answers, one per line. Optionally: Name | Wikipedia article | alias, alias")
	fmt.Println("Finish with an empty line.")
	in := bufio.NewScanner(os.Stdin)
	for {
		fmt.Print("  > ")
		if !in.Scan() || strings.TrimSpace(in.Text()) == "" {
			break
		}
		if c, ok := manage.ParseCandidate(in.Text()); ok {
			q.Candidates = append(q.Candidates, c)
		}
	}
	return q
}

func listPool(dir string) error {
	ill, err := content.Load(dir)
	if err != nil {
		return err
	}
	if len(ill.Questions.Pool) == 0 {
		fmt.Println("The pool is empty - once scheduled days run out, past questions are rerun.")
		fmt.Println("Add some with `illion questions add`.")
		return nil
	}
	per := ill.QuestionsPerDay()
	fmt.Printf("%d questions waiting (%d a day, so about %d days' worth), oldest first:\n",
		len(ill.Questions.Pool), per, (len(ill.Questions.Pool)+per-1)/per)
	for i, q := range ill.Questions.Pool {
		status := "answers ready"
		if ill.PoolAnswers == nil || ill.PoolAnswers.Question(q.ID) == nil {
			status = "no answers yet"
		}
		fmt.Printf("  %3d. %s  (%s)\n", i+1, q.Prompt, status)
	}
	return nil
}

func cmdMaintain(args []string) error {
	fs := flag.NewFlagSet("maintain", flag.ExitOnError)
	dir := fs.String("dir", "", "an illion folder, or a folder of illions (default: your games)")
	lead := fs.Int("lead", 1, "days ahead to prepare besides today")
	fs.Parse(args)
	var dirs []string
	switch {
	case *dir == "":
		d, err := gameDir("", "")
		if err != nil {
			s, serr := site.Load(site.DataDir())
			if serr != nil {
				return err
			}
			if dirs, err = server.FindIllions(s.Games.Dir); err != nil {
				return err
			}
		} else {
			dirs = []string{d}
		}
	default:
		if _, err := os.Stat(filepath.Join(*dir, content.ConfigFile)); err == nil {
			dirs = []string{*dir}
		} else {
			var err error
			if dirs, err = server.FindIllions(*dir); err != nil {
				return err
			}
		}
	}
	ctx, stop := signalContext()
	defer stop()
	client := wikiClient()
	client.Log = os.Stdout
	failed := false
	for _, d := range dirs {
		rep, err := manage.Maintain(ctx, d, manage.Options{Wiki: client, Lead: *lead, Log: os.Stdout, Now: time.Now()})
		fmt.Printf("%s: %s\n", filepath.Base(d), rep)
		for _, w := range rep.Warnings {
			fmt.Printf("  warning: %s\n", w)
		}
		if err != nil {
			fmt.Printf("  error: %v\n", err)
			failed = true
		}
	}
	if failed {
		return exitCode(1)
	}
	return nil
}
