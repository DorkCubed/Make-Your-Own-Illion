// Command illion builds and serves rarity trivia games ("illions").
//
// Run `illion` with no arguments: the first time it walks you through setup,
// after that it starts your games.
//
//	illion setup                              set up hosting, the admin page and your game
//	illion start                              run everything configured by setup
//	illion questions add                      add a question (answers are filled automatically)
//	illion service install                    run as a system service (Linux)
//
//	illion new       <dir> --name Myillion    scaffold a new illion
//	illion validate  --dir <dir>              check every file for mistakes
//	illion schedule  --dir <dir>              move pool questions onto empty dates
//	illion autofill  --dir <dir> [--ahead 7]  draft answers/<date>.xml from questions.xml
//	illion review    --dir <dir>              edit drafted answers in your browser
//	illion serve     --dir <dir>              play it at http://localhost:8080
//	illion export    --dir <dir> --out site   write a static website (GitHub Pages etc.)
//	illion report    --dir <dir> --date D     predicted vs actual tiers, and missed answers
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"
	_ "time/tzdata" // timezones work everywhere, even on Windows / scratch containers

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/autofill"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/content"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/export"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/report"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/review"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/scaffold"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/server"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/store"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/wiki"
)

const version = "0.4.0"

const usage = `illion - build your own rarity trivia game

Getting started:
  illion                             first run: set up; afterwards: start your games
  illion setup                       set up (or change) hosting, the admin page and your games
  illion start                       run everything setup configured
  illion questions add               add a question - its answers are filled in automatically
  illion questions list              what's waiting in the pool
  illion service install|uninstall|status   run illion as a system service (Linux, systemd)

Tools:
  illion maintain [--dir D]          schedule pool questions for today/tomorrow and fill answers
  illion new <dir> --name <Name>     scaffold a new illion
  illion validate [--dir D]          check an illion for mistakes
  illion schedule [--dir D]          move <pool> questions onto empty dates
  illion autofill [--dir D] [flags]  draft answers from questions.xml using Wikimedia
  illion review [--dir D]            check and edit drafted answers in your browser
  illion serve [--dir D] [flags]     run the game (or every game in a folder)
  illion export [--dir D] --out site write a static website (GitHub Pages etc.)
  illion report [--dir D] --date D   predicted vs actual tiers, source accuracy, missed answers
  illion misses --date D             just the missed answers
  illion version

Run "illion <command> -h" for a command's flags.
`

func main() {
	log.SetFlags(0)
	cmd, args := "", []string(nil)
	if len(os.Args) >= 2 {
		cmd, args = os.Args[1], os.Args[2:]
	}
	var err error
	switch cmd {
	case "":
		err = cmdDefault()
	case "setup":
		err = cmdSetup(args)
	case "start":
		err = cmdStart(args)
	case "service":
		err = cmdService(args)
	case "questions":
		err = cmdQuestions(args)
	case "maintain":
		err = cmdMaintain(args)
	case "new":
		err = cmdNew(args)
	case "validate", "lint":
		err = cmdValidate(args)
	case "autofill":
		err = cmdAutofill(args)
	case "schedule":
		err = cmdSchedule(args)
	case "review":
		err = cmdReview(args)
	case "report":
		err = cmdReport(args)
	case "export":
		err = cmdExport(args)
	case "serve":
		err = cmdServe(args)
	case "misses":
		err = cmdMisses(args)
	case "version", "--version", "-v":
		fmt.Println("illion", version)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", cmd, usage)
		os.Exit(2)
	}
	if err != nil {
		var exit exitCode
		if errors.As(err, &exit) {
			os.Exit(int(exit))
		}
		log.Fatalf("illion %s: %v", cmd, err)
	}
}

type exitCode int

func (e exitCode) Error() string { return fmt.Sprintf("exit %d", int(e)) }

func defaultDir() string {
	if d := os.Getenv("ILLION_DIR"); d != "" {
		return d
	}
	return "."
}

// ------------------------------------------------------------------- new

func cmdNew(args []string) error {
	fs := flag.NewFlagSet("new", flag.ExitOnError)
	name := fs.String("name", "", "the game's name, e.g. Planetillion")
	// Allow the directory before or after the flags.
	var dir string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		dir, args = args[0], args[1:]
	}
	fs.Parse(args)
	if dir == "" {
		dir = fs.Arg(0)
	}
	if dir == "" {
		return errors.New("usage: illion new <dir> --name <Name>")
	}
	if *name == "" {
		*name = filepath.Base(dir)
	}
	if err := scaffold.Create(dir, *name, time.Now()); err != nil {
		return err
	}
	fmt.Printf("Created %s in %s\n\nNext:\n  illion autofill --dir %s\n  illion serve --dir %s\n", *name, dir, dir, dir)
	return nil
}

// -------------------------------------------------------------- validate

func cmdValidate(args []string) error {
	fs := flag.NewFlagSet("validate", flag.ExitOnError)
	dir := fs.String("dir", defaultDir(), "illion folder")
	strict := fs.Bool("strict", false, "treat warnings as errors")
	today := fs.String("today", "", "pretend today is this date (YYYY-MM-DD)")
	fs.Parse(args)

	ill, err := content.Load(*dir)
	if err != nil {
		return err
	}
	t := *today
	if t == "" {
		t = ill.Today(time.Now())
	}
	issues := ill.Validate(t)
	gha := os.Getenv("GITHUB_ACTIONS") == "true"
	for _, i := range issues {
		if gha { // shows up as an annotation on the file in the PR
			level := "warning"
			if i.Level == content.Error {
				level = "error"
			}
			fmt.Printf("::%s file=%s::%s\n", level, filepath.ToSlash(filepath.Join(*dir, i.File)), i.Msg)
		} else {
			fmt.Println(i)
		}
	}
	errs, warns := 0, 0
	for _, i := range issues {
		if i.Level == content.Error {
			errs++
		} else {
			warns++
		}
	}
	fmt.Printf("%s: %d error(s), %d warning(s)\n", ill.Config.Name, errs, warns)
	if errs > 0 || (*strict && warns > 0) {
		return exitCode(1)
	}
	return nil
}

// -------------------------------------------------------------- autofill

func cmdAutofill(args []string) error {
	fs := flag.NewFlagSet("autofill", flag.ExitOnError)
	dir := fs.String("dir", defaultDir(), "illion folder")
	date := fs.String("date", "", "fill just this date (YYYY-MM-DD); past dates allowed")
	ahead := fs.Int("ahead", 7, "fill today and this many days ahead")
	refresh := fs.Bool("refresh", false, "re-score questions that already have answers (reviewed/locked answers keep their tiers)")
	contact := fs.String("contact", os.Getenv("ILLION_CONTACT"), "URL or email for the Wikimedia User-Agent (or set ILLION_CONTACT)")
	cache := fs.String("cache", ".illion-cache", "cache directory for Wikimedia responses (empty disables)")
	fs.Parse(args)

	ill, err := content.Load(*dir)
	if err != nil {
		return err
	}
	var dates []string
	if *date != "" {
		dates = []string{*date}
	} else {
		// Only today and the future: never re-tier a day people already played.
		today := ill.Today(time.Now())
		end := addDays(today, *ahead)
		for _, d := range ill.Dates() {
			if d >= today && d <= end {
				dates = append(dates, d)
			}
		}
	}
	if len(dates) == 0 {
		fmt.Println("Nothing scheduled in that range.")
		return nil
	}
	if *contact == "" {
		fmt.Fprintln(os.Stderr, "note: set --contact or ILLION_CONTACT (a URL or email) so Wikimedia can reach you if needed")
	}
	client := wiki.NewClient(*contact, *cache)
	client.Log = os.Stdout
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	results, err := autofill.Run(ctx, ill, client, autofill.Options{Dates: dates, Refresh: *refresh, Log: os.Stdout})
	for _, r := range results {
		status := "unchanged"
		if r.Written {
			status = fmt.Sprintf("wrote %s (%s)", filepath.ToSlash(filepath.Join(content.AnswersDir, r.Date+".xml")), strings.Join(r.Filled, ", "))
		}
		fmt.Printf("%s: %s\n", r.Date, status)
		for _, w := range r.Warnings {
			fmt.Printf("  warning: %s\n", w)
		}
	}
	return err
}

// -------------------------------------------------------------- schedule

func cmdSchedule(args []string) error {
	fs := flag.NewFlagSet("schedule", flag.ExitOnError)
	dir := fs.String("dir", defaultDir(), "illion folder")
	ahead := fs.Int("ahead", 14, "fill empty dates from today to this many days ahead")
	perDay := fs.Int("per-day", 0, "questions per day (default: <schedule questions> or a typical day's size)")
	fs.Parse(args)
	ill, err := content.Load(*dir)
	if err != nil {
		return err
	}
	done, err := review.Schedule(ill, time.Now(), *ahead, *perDay)
	if err != nil {
		return err
	}
	if len(done) == 0 {
		fmt.Printf("Nothing to do: no empty dates in the next %d days, or not enough pool questions (%d left) for a full day.\n", *ahead, len(ill.Questions.Pool))
		return nil
	}
	for _, d := range done {
		fmt.Printf("%s: %s\n", d.Date, strings.Join(d.Questions, ", "))
	}
	fmt.Println("\nNext: illion autofill --dir", *dir)
	return nil
}

// ---------------------------------------------------------------- review

func cmdReview(args []string) error {
	fs := flag.NewFlagSet("review", flag.ExitOnError)
	dir := fs.String("dir", defaultDir(), "illion folder")
	addr := fs.String("addr", "127.0.0.1:8090", "listen address (keep it on localhost - this page can edit your files)")
	contact := fs.String("contact", os.Getenv("ILLION_CONTACT"), "URL or email for the Wikimedia User-Agent (or set ILLION_CONTACT)")
	cache := fs.String("cache", ".illion-cache", "cache directory for Wikimedia responses")
	fs.Parse(args)
	if _, err := content.Load(*dir); err != nil {
		return err
	}
	client := wiki.NewClient(*contact, *cache)
	client.Log = os.Stdout
	rs := &review.Server{Dir: *dir, Wiki: client}
	hs := &http.Server{Addr: *addr, Handler: rs.Handler(), ReadHeaderTimeout: 10 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	go func() {
		<-ctx.Done()
		hs.Close()
	}()
	log.Printf("reviewing %s on http://%s (Ctrl+C to stop)", *dir, *addr)
	if err := hs.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// ---------------------------------------------------------------- export

func cmdExport(args []string) error {
	fs := flag.NewFlagSet("export", flag.ExitOnError)
	dir := fs.String("dir", defaultDir(), "an illion folder, or a folder of illions")
	out := fs.String("out", "site", "folder to write the website into")
	through := fs.String("through", "", "last date to publish (default: today in each game's timezone) - never publish the future")
	force := fs.Bool("force", false, "export even if validation finds errors")
	fs.Parse(args)

	var dirs []string
	single := false
	if _, err := os.Stat(filepath.Join(*dir, content.ConfigFile)); err == nil {
		dirs, single = []string{*dir}, true
	} else {
		var err error
		if dirs, err = server.FindIllions(*dir); err != nil {
			return err
		}
	}
	for _, d := range dirs {
		ill, err := content.Load(d)
		if err != nil {
			return err
		}
		day := *through
		if day == "" {
			day = ill.Today(time.Now())
		}
		if issues := ill.Validate(day); content.HasErrors(issues) && !*force {
			for _, i := range issues {
				if i.Level == content.Error {
					fmt.Println(i)
				}
			}
			return fmt.Errorf("%s has errors - fix them or pass --force", d)
		}
	}
	opts := export.Options{Through: *through}
	var results []export.Result
	if single {
		ill, err := content.Load(*dir)
		if err != nil {
			return err
		}
		r, err := export.Game(ill, *out, opts)
		if err != nil {
			return err
		}
		results = append(results, r)
	} else {
		var err error
		if results, err = export.All(*dir, *out, opts); err != nil {
			return err
		}
	}
	for _, r := range results {
		days := "days"
		if r.Days == 1 {
			days = "day"
		}
		fmt.Printf("%s: %d %s (latest %s) -> %s\n", r.Name, r.Days, days, r.Last, filepath.ToSlash(r.Dir))
	}
	fmt.Printf("\nUpload %s to any static host, or try it locally:  python -m http.server -d %s\n", filepath.ToSlash(*out), filepath.ToSlash(*out))
	return nil
}

// ---------------------------------------------------------------- report

func cmdReport(args []string) error {
	fs := flag.NewFlagSet("report", flag.ExitOnError)
	dir := fs.String("dir", defaultDir(), "illion folder")
	db := fs.String("db", "illion.db", "SQLite file the server writes to")
	date := fs.String("date", "", "day to report (YYYY-MM-DD, default yesterday)")
	fs.Parse(args)
	ill, err := content.Load(*dir)
	if err != nil {
		return err
	}
	if *date == "" {
		*date = addDays(ill.Today(time.Now()), -1)
	}
	st, err := store.Open(*db)
	if err != nil {
		return err
	}
	defer st.Close()
	r, err := report.Build(context.Background(), ill, st, *date)
	if err != nil {
		return err
	}
	r.Print(os.Stdout)
	return nil
}

// ----------------------------------------------------------------- serve

func cmdServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	dir := fs.String("dir", defaultDir(), "an illion folder, or a folder of illions to serve them all")
	addr := fs.String("addr", "", "listen address (default :$PORT or :8080)")
	db := fs.String("db", "illion.db", "SQLite file for guesses and player data (one game)")
	data := fs.String("data", "data", "folder for each game's SQLite file (several games)")
	today := fs.String("today", "", "pin today to a date (YYYY-MM-DD) - handy for previews")
	fs.Parse(args)

	if *addr == "" {
		*addr = ":8080"
		if p := os.Getenv("PORT"); p != "" {
			*addr = ":" + p
		}
	}
	opts := server.Options{Today: *today}
	var handler http.Handler
	what := *dir
	if _, err := os.Stat(filepath.Join(*dir, content.ConfigFile)); err == nil {
		st, err := store.Open(*db)
		if err != nil {
			return err
		}
		defer st.Close()
		srv, err := server.New(*dir, st, opts)
		if err != nil {
			return err
		}
		handler = srv.Handler()
	} else {
		hub, err := server.NewHub(*dir, *data, opts)
		if err != nil {
			return err
		}
		defer hub.Close()
		handler = hub.Handler()
		var names []string
		for _, g := range hub.Games() {
			names = append(names, "/"+g.Slug+"/")
		}
		what = fmt.Sprintf("%d games (%s)", len(names), strings.Join(names, ", "))
	}
	hs := &http.Server{Addr: *addr, Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		hs.Shutdown(shutdown)
	}()
	host := *addr
	if strings.HasPrefix(host, ":") {
		host = "localhost" + host
	}
	log.Printf("serving %s on http://%s (Ctrl+C to stop)", what, host)
	if err := hs.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// ---------------------------------------------------------------- misses

func cmdMisses(args []string) error {
	fs := flag.NewFlagSet("misses", flag.ExitOnError)
	db := fs.String("db", "illion.db", "SQLite file the server writes to")
	date := fs.String("date", "", "day to report (YYYY-MM-DD)")
	limit := fs.Int("limit", 30, "how many to show")
	fs.Parse(args)
	if *date == "" {
		return errors.New("--date is required")
	}
	st, err := store.Open(*db)
	if err != nil {
		return err
	}
	defer st.Close()
	misses, err := st.Misses(context.Background(), *date, *limit)
	if err != nil {
		return err
	}
	if len(misses) == 0 {
		fmt.Println("No unmatched answers.")
		return nil
	}
	fmt.Println("Most common answers that matched nothing (missing aliases? forgotten answers?):")
	for _, m := range misses {
		fmt.Printf("  %4d  %-20s %s\n", m.Count, m.Question, m.Input)
	}
	return nil
}

func addDays(date string, n int) string {
	t, err := time.Parse(content.DateLayout, date)
	if err != nil {
		return date
	}
	return t.AddDate(0, 0, n).Format(content.DateLayout)
}
