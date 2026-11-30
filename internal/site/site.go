// Package site is the host's own configuration: how the games are hosted,
// where the admin page lives, logging and git sync. It is written by
// `illion setup` to <data>/site.xml and never committed: it holds secrets
// (the admin password hash and session key).
package site

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"

	"golang.org/x/crypto/bcrypt"
)

// Hosting modes.
const (
	Pages = "pages" // static site on GitHub Pages, built by GitHub Actions
	Proxy = "proxy" // plain HTTP on a local port, behind the owner's reverse proxy
	HTTPS = "https" // public HTTPS on :443 with a Let's Encrypt certificate
)

// Site is <data>/site.xml.
type Site struct {
	XMLName xml.Name `xml:"site"`
	Hosting Hosting  `xml:"hosting"`
	Games   Games    `xml:"games"`
	Log     Log      `xml:"log"`
	Admin   Admin    `xml:"admin"`
	Sync    Sync     `xml:"sync"`

	path string
}

// Hosting says how players reach the games.
type Hosting struct {
	Mode   string `xml:"mode,attr"`
	Addr   string `xml:"addr,attr"`   // proxy: where to listen, e.g. 127.0.0.1:8080
	Domain string `xml:"domain,attr"` // https: e.g. play.example.com
	Email  string `xml:"email,attr"`  // https: Let's Encrypt account email (optional)
}

// Games says where the illions are.
type Games struct {
	Dir string `xml:"dir,attr"` // folder of illions; each is served at /<name>/ (or / when there's one)
}

// Log configures the log file.
type Log struct {
	File  string `xml:"file,attr"`
	MaxMB int    `xml:"maxMB,attr"`
	Keep  int    `xml:"keep,attr"`
}

// Admin is the private review page.
type Admin struct {
	Path         string `xml:"path,attr"`         // secret URL path, e.g. "admin-3f9c…"
	PasswordHash string `xml:"passwordHash,attr"` // bcrypt
	SessionKey   string `xml:"sessionKey,attr"`   // hex; signs login cookies
}

// Sync keeps the game folder in step with a git remote.
type Sync struct {
	Git string `xml:"git,attr"` // "off" or "push" (commit and push content changes hourly)
}

// DataDir is where host files live: $ILLION_DATA or ./data.
func DataDir() string {
	if d := os.Getenv("ILLION_DATA"); d != "" {
		return d
	}
	return "data"
}

// FileName is site.xml's path inside a data dir.
func FileName(dataDir string) string { return filepath.Join(dataDir, "site.xml") }

// ErrNotSetUp means `illion setup` hasn't run yet.
var ErrNotSetUp = errors.New("illion isn't set up yet - run `illion setup`")

// Load reads <dataDir>/site.xml.
func Load(dataDir string) (*Site, error) {
	path := FileName(dataDir)
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotSetUp
	}
	if err != nil {
		return nil, err
	}
	var s Site
	if err := xml.Unmarshal(raw, &s); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	s.path = path
	s.ApplyDefaults()
	return &s, nil
}

// New starts a fresh configuration in dataDir.
func New(dataDir string) *Site {
	s := &Site{path: FileName(dataDir)}
	s.ApplyDefaults()
	return s
}

// ApplyDefaults fills anything left out.
func (s *Site) ApplyDefaults() {
	if s.Hosting.Mode == "" {
		s.Hosting.Mode = Pages
	}
	if s.Hosting.Addr == "" {
		s.Hosting.Addr = "127.0.0.1:8080"
	}
	if s.Games.Dir == "" {
		s.Games.Dir = "illions"
	}
	if s.Log.File == "" {
		s.Log.File = filepath.Join(filepath.Dir(s.path), "illion.log")
	}
	if s.Log.MaxMB <= 0 {
		s.Log.MaxMB = 10
	}
	if s.Log.Keep <= 0 {
		s.Log.Keep = 3
	}
	if s.Sync.Git == "" {
		s.Sync.Git = "off"
	}
}

// Path is where this configuration is saved.
func (s *Site) Path() string { return s.path }

// Save writes site.xml, readable only by its owner.
func (s *Site) Save() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	raw, err := xml.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	head := []byte(xml.Header + "<!-- Written by `illion setup`. Holds secrets: never commit or share this file. -->\n")
	return os.WriteFile(s.path, append(append(head, raw...), '\n'), 0o600)
}

// NewAdmin makes a fresh secret admin path, password and session key. The
// password is returned once, in the clear, to show the owner.
func NewAdmin() (Admin, string, error) {
	path, err := randomString(24, "abcdefghijkmnpqrstuvwxyz23456789")
	if err != nil {
		return Admin{}, "", err
	}
	password, err := randomString(20, "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnpqrstuvwxyz23456789")
	if err != nil {
		return Admin{}, "", err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return Admin{}, "", err
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return Admin{}, "", err
	}
	return Admin{Path: "admin-" + path, PasswordHash: string(hash), SessionKey: hex.EncodeToString(key)}, password, nil
}

func randomString(n int, alphabet string) (string, error) {
	out := make([]byte, n)
	max := big.NewInt(int64(len(alphabet)))
	for i := range out {
		v, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		out[i] = alphabet[v.Int64()]
	}
	return string(out), nil
}
