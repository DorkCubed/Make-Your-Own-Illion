package server

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/content"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/store"
)

// Hub serves several illions from one process: each at /<slug>/, with an
// index page at / listing them. Each game keeps its guesses in its own
// SQLite file, <dataDir>/<slug>.db.
type Hub struct {
	games  []HubGame
	mux    *http.ServeMux
	stores []*store.Store
}

// FindIllions lists the illion folders directly inside root.
func FindIllions(root string) ([]string, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var dirs []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(root, e.Name())
		if _, err := os.Stat(filepath.Join(dir, content.ConfigFile)); err == nil {
			dirs = append(dirs, dir)
		}
	}
	sort.Strings(dirs)
	return dirs, nil
}

// NewHub loads every illion in root.
func NewHub(root, dataDir string, opts Options) (*Hub, error) {
	dirs, err := FindIllions(root)
	if err != nil {
		return nil, err
	}
	if len(dirs) == 0 {
		return nil, fmt.Errorf("no illions (folders with %s) in %s", content.ConfigFile, root)
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	h := &Hub{mux: http.NewServeMux()}
	seen := map[string]string{}
	for _, dir := range dirs {
		ill, err := content.Load(dir)
		if err != nil {
			h.Close()
			return nil, fmt.Errorf("%s: %w", dir, err)
		}
		slug := ill.Slug()
		if slug == "" {
			h.Close()
			return nil, fmt.Errorf("%s: the game needs a name", dir)
		}
		if other, dup := seen[slug]; dup {
			h.Close()
			return nil, fmt.Errorf("%s and %s would both be served at /%s/ - rename one", other, dir, slug)
		}
		seen[slug] = dir
		st, err := store.Open(filepath.Join(dataDir, slug+".db"))
		if err != nil {
			h.Close()
			return nil, err
		}
		h.stores = append(h.stores, st)
		srv, err := New(dir, st, opts)
		if err != nil {
			h.Close()
			return nil, fmt.Errorf("%s: %w", dir, err)
		}
		prefix := "/" + slug
		if len(dirs) == 1 {
			// Just one game: serve it at / (no list to pick from), and send
			// its /<name>/ address there too.
			h.mux.Handle("/", srv.Handler())
			h.mux.HandleFunc("GET "+prefix+"/", func(w http.ResponseWriter, r *http.Request) {
				target := "/"
				if r.URL.RawQuery != "" {
					target += "?" + r.URL.RawQuery
				}
				http.Redirect(w, r, target, http.StatusMovedPermanently)
			})
			h.games = append(h.games, HubEntry(ill))
			return h, nil
		}
		inner := http.StripPrefix(prefix, srv.Handler())
		h.mux.Handle(prefix+"/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			inner.ServeHTTP(w, withPrefix(r, prefix))
		}))
		h.mux.HandleFunc("GET "+prefix, func(w http.ResponseWriter, r *http.Request) { // exact: no trailing slash
			target := prefix + "/"
			if r.URL.RawQuery != "" {
				target += "?" + r.URL.RawQuery
			}
			http.Redirect(w, r, target, http.StatusMovedPermanently)
		})
		h.games = append(h.games, HubEntry(ill))
	}
	h.mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		RenderHub(w, h.games)
	})
	h.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	return h, nil
}

// Handler is the HTTP entry point.
func (h *Hub) Handler() http.Handler { return securityHeaders(h.mux) }

// Games lists what the hub serves.
func (h *Hub) Games() []HubGame { return h.games }

// Close closes every game's database.
func (h *Hub) Close() error {
	var errs []error
	for _, st := range h.stores {
		errs = append(errs, st.Close())
	}
	return errors.Join(errs...)
}
