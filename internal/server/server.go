// Package server serves an illion: the game page, its JSON API and the
// guess log.
package server

import (
	"crypto/rand"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/content"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/game"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/store"
)

//go:embed web
var webFS embed.FS

// Options configures a Server.
type Options struct {
	// Today pins "today" to a date (for previews and tests). Empty = real clock.
	Today string
	// Now is the clock. Defaults to time.Now.
	Now func() time.Time
	// Logger defaults to the standard logger.
	Logger *log.Logger
}

// Server serves one illion folder.
type Server struct {
	dir   string
	store *store.Store
	opts  Options

	mu          sync.Mutex // guards everything below, and serialises guesses
	ill         *content.Illion
	tiers       *game.Tiers
	days        map[string]*game.Day
	fingerprint string
	checked     time.Time

	// Settled points for past days, which can't change any more. It has its
	// own lock because it's used while mu is held for a guess.
	settledMu  sync.Mutex
	settledFor *content.Illion
	settled    map[string]map[string]map[string]game.Scored // date -> question -> answer

	ogMu  sync.Mutex
	ogFor *content.Illion
	ogPNG []byte
}

// New loads the illion and prepares the server.
func New(dir string, st *store.Store, opts Options) (*Server, error) {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Logger == nil {
		opts.Logger = log.Default()
	}
	s := &Server{dir: dir, store: st, opts: opts}
	if err := s.reload(true); err != nil {
		return nil, err
	}
	return s, nil
}

// Handler is the HTTP entry point.
func (s *Server) Handler() http.Handler {
	static, _ := fs.Sub(webFS, "web/static")
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.handleIndex)
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /logo/{name}", s.handleLogo)
	mux.HandleFunc("GET /favicon/{name}", s.handleFavicon)
	mux.HandleFunc("GET /og.png", s.handleOG)
	mux.HandleFunc("GET /api/day", s.handleDay)
	mux.HandleFunc("GET /api/days", s.handleDays)
	mux.HandleFunc("POST /api/start", s.handleStart)
	mux.HandleFunc("POST /api/guess", s.handleGuess)
	mux.HandleFunc("GET /api/reveal", s.handleReveal)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	return securityHeaders(mux)
}

// snapshot returns the current content, reloading it if files changed.
func (s *Server) snapshot() (*content.Illion, *game.Tiers) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.checked) > 2*time.Second {
		if err := s.reload(false); err != nil {
			s.opts.Logger.Printf("reload: %v (still serving the previous version)", err)
		}
	}
	return s.ill, s.tiers
}

// reload re-reads the illion when any of its files changed. Caller holds mu
// (or is New).
func (s *Server) reload(force bool) error {
	s.checked = time.Now()
	fp := s.computeFingerprint()
	if !force && fp == s.fingerprint {
		return nil
	}
	ill, err := content.Load(s.dir)
	if err != nil {
		s.fingerprint = fp // don't retry a broken file every request
		return err
	}
	s.ill, s.tiers, s.fingerprint, s.days = ill, game.NewTiers(&ill.Config), fp, map[string]*game.Day{}
	s.settledMu.Lock()
	s.settledFor, s.settled = ill, map[string]map[string]map[string]game.Scored{}
	s.settledMu.Unlock()
	if !force {
		s.opts.Logger.Printf("reloaded %s", s.dir)
	}
	return nil
}

func (s *Server) computeFingerprint() string {
	var b strings.Builder
	stamp := func(p string) {
		if fi, err := os.Stat(p); err == nil {
			fmt.Fprintf(&b, "%s:%d:%d;", p, fi.ModTime().UnixNano(), fi.Size())
		}
	}
	for _, f := range []string{content.ConfigFile, content.ThemeFile, content.QuestionsName} {
		stamp(filepath.Join(s.dir, f))
	}
	entries, _ := os.ReadDir(filepath.Join(s.dir, content.AnswersDir))
	for _, e := range entries {
		stamp(filepath.Join(s.dir, content.AnswersDir, e.Name()))
	}
	return b.String()
}

// day returns the playable game for a date (cached per content version).
func (s *Server) day(ill *content.Illion, date string) (*game.Day, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ill != ill { // content reloaded since the snapshot; build from the snapshot anyway
		return game.BuildDay(ill, date)
	}
	if d, ok := s.days[date]; ok {
		return d, nil
	}
	d, err := game.BuildDay(ill, date)
	if err != nil {
		return nil, err
	}
	s.days[date] = d
	return d, nil
}

func (s *Server) today(ill *content.Illion) string {
	if s.opts.Today != "" {
		return s.opts.Today
	}
	return ill.Today(s.opts.Now())
}

// latestPlayable is the most recent playable date on or before today.
func latestPlayable(ill *content.Illion, today string) string {
	dates := ill.Dates()
	sort.Sort(sort.Reverse(sort.StringSlice(dates)))
	for _, d := range dates {
		if d <= today && ill.Playable(d) {
			return d
		}
	}
	return ""
}

// The timer. Players never lose time while the server checks an answer: the
// page pauses its countdown during each check. The server keeps the real
// clock (so reloading doesn't reset it) and allows a little extra per check
// for network delay, capped so a modified page can't pause forever.
const (
	timerSlack        = 5 * time.Second  // page load, rendering, the final request
	checkAllowance    = 2 * time.Second  // per answer checked
	maxCheckAllowance = 15 * time.Second // in total
)

func deadline(start time.Time, limit, attempts int) time.Time {
	allowance := min(time.Duration(attempts)*checkAllowance, maxCheckAllowance)
	return start.Add(time.Duration(limit)*time.Second + timerSlack + allowance)
}

const cookieName = "illion_player"

// player identifies the browser with a random, anonymous id.
func player(w http.ResponseWriter, r *http.Request) string {
	if c, err := r.Cookie(cookieName); err == nil && len(c.Value) == 32 {
		if _, err := hex.DecodeString(c.Value); err == nil {
			return c.Value
		}
	}
	buf := make([]byte, 16)
	_, _ = rand.Read(buf)
	id := hex.EncodeToString(buf)
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: id, Path: "/", MaxAge: 400 * 24 * 3600,
		HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
	})
	return id
}

func securityHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.ServeHTTP(w, r)
	})
}
