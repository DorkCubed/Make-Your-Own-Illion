package app

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/site"
)

func copyTree(t *testing.T, src, dst string) {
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

func TestHost(t *testing.T) {
	root := t.TempDir()
	copyTree(t, "../../illions/brazillion", filepath.Join(root, "illions", "brazillion"))
	dataDir := filepath.Join(root, "data")
	s := site.New(dataDir)
	s.Hosting.Mode = site.Proxy
	s.Games.Dir = filepath.Join(root, "illions")
	admin, password, err := site.NewAdmin()
	if err != nil {
		t.Fatal(err)
	}
	s.Admin = admin
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}

	h, err := Build(dataDir, Options{Today: "2026-11-30", Stdout: io.Discard, Offline: true})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	ts := httptest.NewServer(h.Handler)
	defer ts.Close()
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	get := func(path string) (int, string) {
		resp, err := c.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}

	// The game is at /.
	if code, body := get("/api/day"); code != 200 || !strings.Contains(body, "Brazillion") {
		t.Fatalf("game api = %d", code)
	}
	// The admin page needs its secret path and the password.
	if code, _ := get("/admin/"); code == 200 {
		t.Error("a guessable admin path shouldn't exist")
	}
	prefix := "/" + s.Admin.Path
	if _, body := get(prefix + "/"); !strings.Contains(body, `name="password"`) {
		t.Fatal("expected the login form")
	}
	resp, err := c.PostForm(ts.URL+prefix+"/login", url.Values{"password": {password}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if _, body := get(prefix + "/"); !strings.Contains(body, "Illion admin") || strings.Contains(body, `name="password"`) {
		t.Fatal("expected the admin page after signing in")
	}
	var list struct {
		Total int `json:"total"`
	}
	_, body := get(prefix + "/api/list?tab=upcoming")
	json.Unmarshal([]byte(body), &list)
	if list.Total != 3 {
		t.Errorf("upcoming days = %d (%s)", list.Total, body)
	}

	// Nov 30 - Dec 2 are scheduled and the 3-question pool covers Dec 3:
	// four days of new questions, so no warning.
	var ov struct {
		Runway struct {
			Days int    `json:"days"`
			Last string `json:"last"`
			Warn bool   `json:"warn"`
		} `json:"runway"`
	}
	_, body = get(prefix + "/api/overview")
	json.Unmarshal([]byte(body), &ov)
	if ov.Runway.Days != 4 || ov.Runway.Last != "2026-12-03" || ov.Runway.Warn {
		t.Errorf("runway = %+v", ov.Runway)
	}

	// Add a question through the admin API: it goes to the end of the pool.
	req, _ := http.NewRequest("POST", ts.URL+prefix+"/api/questions", bytes.NewBufferString(
		`{"prompt":"Name a Brazilian World Cup winning captain","candidates":"Bellini\nCafu\nDunga"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Illion-Review", "1")
	resp, err = c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(b), `"id":"name-a-brazilian-world-cup-winning"`) {
		t.Fatalf("add question = %d %s", resp.StatusCode, b)
	}
	_, body = get(prefix + "/api/list?tab=pool")
	if !strings.Contains(body, "Name a Brazilian World Cup winning captain") {
		t.Fatalf("pool = %s", body)
	}
	// Without the CSRF header, changes are refused.
	resp, _ = c.Post(ts.URL+prefix+"/api/questions", "application/json", strings.NewReader(`{"prompt":"x","candidates":"y"}`))
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("cross-site add = %d", resp.StatusCode)
	}
	// The log file was written.
	if info, err := os.Stat(filepath.Join(dataDir, "illion.log")); err != nil || info.Size() == 0 {
		t.Error("expected a log file")
	}
}
