package server

import (
	"context"
	"encoding/json"
	"html/template"
	"io"
	"io/fs"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/content"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/i18n"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/og"
)

var (
	pageTmpl = template.Must(template.ParseFS(webFS, "web/index.html"))
	hubTmpl  = template.Must(template.ParseFS(webFS, "web/hub.html"))
)

// StaticFiles are the page's scripts and styles (served at static/).
func StaticFiles() fs.FS {
	sub, _ := fs.Sub(webFS, "web/static")
	return sub
}

// PageOptions says how a game page is being served.
type PageOptions struct {
	Mode    string // "server" (answers judged by the Go server) or "static" (judged in the browser)
	PageURL string // absolute URL of the game page, if known; used for link previews
}

type pageData struct {
	Lang, Name, Tagline, LogoEmoji, FontImport string
	Mode, PageURL, OGImage, StringsJSON        string
	LogoSrc, FaviconSrc                        string
	Vars                                       template.CSS
	T                                          map[string]string
}

// RenderPage writes a game's HTML page. Every URL in it is relative, so the
// same page works at "/", under "/<game>/" on a shared server, and on a
// static host.
func RenderPage(w io.Writer, ill *content.Illion, o PageOptions) error {
	t := ill.Theme
	strs := i18n.Strings(ill.Config.UI.Lang, ill.Config.UI.Overrides())
	js, err := json.Marshal(strs)
	if err != nil {
		return err
	}
	pageURL := o.PageURL
	if u := strings.TrimSpace(ill.Config.URL); u != "" {
		pageURL = strings.TrimRight(u, "/") + "/"
	}
	data := pageData{
		Lang:        ill.Config.UI.Lang,
		Name:        ill.Config.Name,
		Tagline:     ill.Config.Tagline,
		LogoEmoji:   t.Logo.Emoji,
		LogoSrc:     LogoPath(ill),
		FaviconSrc:  FaviconPath(ill),
		Vars:        template.CSS(cssVars(ill)),
		Mode:        o.Mode,
		PageURL:     pageURL,
		OGImage:     pageURL + "og.png",
		StringsJSON: string(js),
		T:           strs,
	}
	if strings.HasPrefix(t.Fonts.Import, "https://") {
		data.FontImport = t.Fonts.Import
	}
	return pageTmpl.Execute(w, data)
}

type prefixKey struct{}

// withPrefix records the path a game is mounted under on a shared server.
func withPrefix(r *http.Request, prefix string) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), prefixKey{}, prefix))
}

func requestPageURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	prefix, _ := r.Context().Value(prefixKey{}).(string)
	return scheme + "://" + r.Host + prefix + "/"
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	ill, _ := s.snapshot()
	player(w, r)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := RenderPage(w, ill, PageOptions{Mode: "server", PageURL: requestPageURL(r)}); err != nil {
		s.opts.Logger.Printf("index: %v", err)
	}
}

func (s *Server) handleOG(w http.ResponseWriter, r *http.Request) {
	ill, _ := s.snapshot()
	s.ogMu.Lock()
	if s.ogFor != ill {
		png, err := og.Render(ill)
		if err != nil {
			s.ogMu.Unlock()
			s.fail(w, err)
			return
		}
		s.ogFor, s.ogPNG = ill, png
	}
	png := s.ogPNG
	s.ogMu.Unlock()
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Write(png)
}

// cssVars turns theme.xml into CSS custom properties. Anything that isn't a
// plain hex colour / font list falls back to the default theme, so a typo in
// theme.xml can never inject CSS.
func cssVars(ill *content.Illion) string {
	def := content.DefaultTheme()
	t := ill.Theme
	var b strings.Builder
	palette := func(p, fallback content.Palette) {
		pf, ff := p.Fields(), fallback.Fields()
		for i, kv := range pf {
			v := kv[1]
			if !content.IsHexColor(v) {
				v = ff[i][1]
			}
			b.WriteString("--" + kv[0] + ":" + v + ";")
		}
	}
	font := func(v, fallback string) string {
		if content.IsFontStack(v) {
			return v
		}
		return fallback
	}
	b.WriteString(":root{")
	palette(t.Light, def.Light)
	b.WriteString("--font-heading:" + font(t.Fonts.Heading, def.Fonts.Heading) + ";")
	b.WriteString("--font-body:" + font(t.Fonts.Body, def.Fonts.Body) + ";")
	for _, tier := range ill.Config.Tiers {
		c := t.TierStyle(tier.ID).Color
		if !content.IsHexColor(c) {
			c = "#888888"
		}
		b.WriteString("--tier-" + tier.ID + ":" + c + ";")
	}
	b.WriteString("}@media (prefers-color-scheme: dark){:root{")
	palette(t.Dark, def.Dark)
	b.WriteString("}}")
	return b.String()
}

// FaviconPath is where the page loads its tab icon from ("" = the emoji).
func FaviconPath(ill *content.Illion) string {
	f := ill.Theme.Logo.Favicon
	if f == "" {
		f = ill.Theme.Logo.Image
	}
	if f == "" || strings.Contains(f, "..") || filepath.IsAbs(f) {
		return ""
	}
	return "favicon/" + filepath.Base(f)
}

func (s *Server) handleFavicon(w http.ResponseWriter, r *http.Request) {
	ill, _ := s.snapshot()
	p := FaviconPath(ill)
	if p == "" || r.PathValue("name") != filepath.Base(p) {
		http.NotFound(w, r)
		return
	}
	src := ill.Theme.Logo.Favicon
	if src == "" {
		src = ill.Theme.Logo.Image
	}
	w.Header().Set("Cache-Control", "public, max-age=86400")
	http.ServeFile(w, r, filepath.Join(ill.Dir, src))
}

// LogoPath is where the page loads a logo image from ("" when the logo is
// an emoji). Keeping the file's extension lets static hosts send the right
// content type.
func LogoPath(ill *content.Illion) string {
	img := ill.Theme.Logo.Image
	if img == "" || strings.Contains(img, "..") || filepath.IsAbs(img) {
		return ""
	}
	return "logo/" + filepath.Base(img)
}

func (s *Server) handleLogo(w http.ResponseWriter, r *http.Request) {
	ill, _ := s.snapshot()
	p := LogoPath(ill)
	if p == "" || r.PathValue("name") != filepath.Base(p) {
		http.NotFound(w, r)
		return
	}
	http.ServeFile(w, r, filepath.Join(ill.Dir, ill.Theme.Logo.Image))
}

// HubGame is one game on the index page of a shared server.
type HubGame struct {
	Slug, Name, Tagline, Emoji string
	Accent                     template.CSS
}

// HubEntry describes a loaded illion for the index page.
func HubEntry(ill *content.Illion) HubGame {
	accent := ill.Theme.Light.Accent
	if !content.IsHexColor(accent) {
		accent = content.DefaultTheme().Light.Accent
	}
	return HubGame{Slug: ill.Slug(), Name: ill.Config.Name, Tagline: ill.Config.Tagline,
		Emoji: ill.Theme.Logo.Emoji, Accent: template.CSS(accent)}
}

// RenderHub writes the index page listing several games.
func RenderHub(w io.Writer, games []HubGame) error {
	return hubTmpl.Execute(w, games)
}
