// Package app runs a configured illion host - what `illion start` (and the
// system service) does: serve every game, serve the admin page behind its
// secret link and password, keep the next days ready, keep a log, and
// optionally keep a git remote in sync.
package app

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/crypto/acme/autocert"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/admin"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/autofill"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/content"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/manage"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/review"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/server"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/site"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/store"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/wiki"
)

// Options tweak a run (mostly for testing).
type Options struct {
	Today   string // pin "today"
	Stdout  io.Writer
	Offline bool // don't fetch from Wikimedia (tests)
}

// Host is a running illion host.
type Host struct {
	Site    *site.Site
	DataDir string
	Logger  *log.Logger
	Dirs    []string // illion folders
	Handler http.Handler
	Wiki    *wiki.Client
	now     func() time.Time // the pinned "today", or nil for the real clock

	closers []func() error
}

// Build loads site.xml and assembles the handlers, without listening.
func Build(dataDir string, opts Options) (*Host, error) {
	s, err := site.Load(dataDir)
	if err != nil {
		return nil, err
	}
	if opts.Stdout == nil {
		opts.Stdout = os.Stderr
	}
	h := &Host{Site: s, DataDir: dataDir}
	logFile, err := site.OpenLog(s.Log.File, s.Log.MaxMB, s.Log.Keep)
	if err != nil {
		return nil, fmt.Errorf("log file: %w", err)
	}
	h.closers = append(h.closers, logFile.Close)
	h.Logger = log.New(io.MultiWriter(opts.Stdout, logFile), "", log.LstdFlags)

	dirs, err := server.FindIllions(s.Games.Dir)
	if err != nil {
		return nil, fmt.Errorf("games folder %s: %w", s.Games.Dir, err)
	}
	if len(dirs) == 0 {
		return nil, fmt.Errorf("no games in %s - run `illion setup`", s.Games.Dir)
	}
	h.Dirs = dirs

	contact := os.Getenv("ILLION_CONTACT")
	if contact == "" && s.Hosting.Domain != "" {
		contact = "https://" + s.Hosting.Domain + "/"
	}
	h.Wiki = wiki.NewClient(contact, filepath.Join(dataDir, "wikimedia-cache"))
	h.Wiki.Log = io.Discard

	// The games: one at /, or several at /<name>/.
	sopts := server.Options{Today: opts.Today, Logger: h.Logger}
	var games http.Handler
	if len(dirs) == 1 {
		ill, err := content.Load(dirs[0])
		if err != nil {
			h.Close()
			return nil, err
		}
		st, err := store.Open(filepath.Join(dataDir, ill.Slug()+".db"))
		if err != nil {
			h.Close()
			return nil, err
		}
		h.closers = append(h.closers, st.Close)
		srv, err := server.New(dirs[0], st, sopts)
		if err != nil {
			h.Close()
			return nil, err
		}
		games = srv.Handler()
	} else {
		hub, err := server.NewHub(s.Games.Dir, dataDir, sopts)
		if err != nil {
			h.Close()
			return nil, err
		}
		h.closers = append(h.closers, hub.Close)
		games = hub.Handler()
	}

	// The admin page, behind its secret path and password.
	auth, err := admin.New(s.Admin)
	if err != nil {
		h.Close()
		return nil, err
	}
	var now func() time.Time
	if opts.Today != "" {
		t, _ := time.Parse(content.DateLayout, opts.Today)
		now = func() time.Time { return t.Add(12 * time.Hour) }
		h.now = now
	}
	var fetch autofill.Wiki = h.Wiki
	if opts.Offline {
		fetch, h.Wiki = nil, nil
	}
	adminPages, err := adminHandler(dirs, fetch, h.Logger, now)
	if err != nil {
		h.Close()
		return nil, err
	}
	mux := http.NewServeMux()
	guarded := auth.Handler(adminPages)
	mux.Handle(auth.Prefix()+"/", guarded)
	mux.Handle(auth.Prefix(), guarded)
	mux.Handle("/", games)
	h.Handler = mux
	return h, nil
}

// adminHandler is the review app for one game, or an index of them.
func adminHandler(dirs []string, w autofill.Wiki, logger *log.Logger, now func() time.Time) (http.Handler, error) {
	newReview := func(dir string) http.Handler {
		return (&review.Server{Dir: dir, Wiki: w, Logger: logger, Now: now, Auth: true}).Handler()
	}
	if len(dirs) == 1 {
		return newReview(dirs[0]), nil
	}
	mux := http.NewServeMux()
	var games []server.HubGame
	for _, dir := range dirs {
		ill, err := content.Load(dir)
		if err != nil {
			return nil, err
		}
		g := server.HubEntry(ill)
		games = append(games, g)
		mux.Handle("/"+g.Slug+"/", http.StripPrefix("/"+g.Slug, newReview(dir)))
	}
	mux.HandleFunc("GET /{$}", func(rw http.ResponseWriter, _ *http.Request) {
		rw.Header().Set("Content-Type", "text/html; charset=utf-8")
		adminIndex.Execute(rw, games)
	})
	return mux, nil
}

var adminIndex = template.Must(template.New("admin").Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1"><meta name="robots" content="noindex"><title>Illion admin</title>
<style>body{font:16px/1.5 system-ui,sans-serif;max-width:560px;margin:40px auto;padding:0 16px;color-scheme:light dark}
a{display:block;padding:14px 16px;margin:10px 0;border:1px solid #8884;border-radius:12px;text-decoration:none;color:inherit}
form{margin-top:24px}</style></head><body><h1>Illion admin</h1><p>Which game?</p>
{{range .}}<a href="{{.Slug}}/"><strong>{{.Emoji}} {{.Name}}</strong><br><small>{{.Tagline}}</small></a>{{end}}
<form method="post" action="logout"><button>Sign out</button></form></body></html>`))

// Close releases files and databases.
func (h *Host) Close() {
	for i := len(h.closers) - 1; i >= 0; i-- {
		h.closers[i]()
	}
}

// AdminURL is where the owner signs in.
func (h *Host) AdminURL() string {
	base := "http://" + h.Site.Hosting.Addr
	if h.Site.Hosting.Mode == site.HTTPS {
		base = "https://" + h.Site.Hosting.Domain
	}
	return base + "/" + h.Site.Admin.Path + "/"
}

// Run serves until ctx is cancelled.
func (h *Host) Run(ctx context.Context) error {
	s := h.Site
	if s.Hosting.Mode != site.Pages {
		go h.upkeep(ctx)
	}
	switch s.Hosting.Mode {
	case site.HTTPS:
		m := &autocert.Manager{
			Prompt:     autocert.AcceptTOS, // accepted during `illion setup`
			HostPolicy: autocert.HostWhitelist(s.Hosting.Domain),
			Cache:      autocert.DirCache(filepath.Join(h.DataDir, "certs")),
			Email:      s.Hosting.Email,
		}
		tlsSrv := &http.Server{Addr: ":443", Handler: h.Handler, TLSConfig: m.TLSConfig(), ReadHeaderTimeout: 10 * time.Second}
		redirect := &http.Server{Addr: ":80", Handler: m.HTTPHandler(nil), ReadHeaderTimeout: 10 * time.Second}
		go shutdownOn(ctx, tlsSrv, redirect)
		go func() {
			if err := redirect.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				h.Logger.Printf("port 80 (needed for the certificate): %v", err)
			}
		}()
		h.Logger.Printf("serving https://%s/ (certificate from Let's Encrypt)", s.Hosting.Domain)
		h.Logger.Printf("admin page: %s", h.AdminURL())
		if err := tlsSrv.ListenAndServeTLS("", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	default: // proxy, and pages (a local preview + admin)
		srv := &http.Server{Addr: s.Hosting.Addr, Handler: h.Handler, ReadHeaderTimeout: 10 * time.Second}
		go shutdownOn(ctx, srv)
		if s.Hosting.Mode == site.Pages {
			h.Logger.Printf("GitHub Pages mode: GitHub Actions publishes the game. This is a local preview: http://%s/", s.Hosting.Addr)
		} else {
			h.Logger.Printf("serving http://%s/ - point your reverse proxy here", s.Hosting.Addr)
		}
		h.Logger.Printf("admin page: %s", h.AdminURL())
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	}
	return nil
}

func shutdownOn(ctx context.Context, servers ...*http.Server) {
	<-ctx.Done()
	sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, s := range servers {
		s.Shutdown(sctx)
	}
}

// upkeep keeps today and tomorrow ready (and the repo in sync) every hour.
func (h *Host) upkeep(ctx context.Context) {
	for {
		for _, dir := range h.Dirs {
			var fetch autofill.Wiki
			if h.Wiki != nil {
				fetch = h.Wiki
			}
			rep, err := manage.Maintain(ctx, dir, manage.Options{Wiki: fetch, Now: h.clock()})
			switch {
			case err != nil:
				h.Logger.Printf("upkeep %s: %v", filepath.Base(dir), err)
			case len(rep.Scheduled)+len(rep.Filled) > 0:
				h.Logger.Printf("upkeep %s: %s", filepath.Base(dir), rep)
			}
			for _, w := range rep.Warnings {
				h.Logger.Printf("upkeep %s: warning: %s", filepath.Base(dir), w)
			}
			if ill, err := content.Load(dir); err == nil {
				if days, last := ill.QuestionRunway(ill.Today(h.clock())); days < content.RunwayWarnDays {
					h.Logger.Printf("upkeep %s: warning: only %d day(s) of new questions left (through %s) - add some with `illion questions add`",
						filepath.Base(dir), days, last)
				}
			}
		}
		if h.Site.Sync.Git == "push" {
			if msg, err := GitSync(ctx, h.Site.Games.Dir); err != nil {
				h.Logger.Printf("git sync: %v", err)
			} else if msg != "" {
				h.Logger.Printf("git sync: %s", msg)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Hour):
		}
	}
}

// clock is the pinned time (--today) or the real one.
func (h *Host) clock() time.Time {
	if h.now != nil {
		return h.now()
	}
	return time.Now()
}
