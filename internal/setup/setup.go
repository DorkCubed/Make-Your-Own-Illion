// Package setup is `illion setup`: an interactive walk-through that sets up
// a host (how the game is reached, the admin page, logging, git sync) and
// creates or edits games. Pressing Enter at every question gives the sample
// game, Brazillion, published on GitHub Pages.
package setup

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/content"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/i18n"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/manage"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/server"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/site"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/wiki"
)

// Wizard is one run of `illion setup`. The function fields let tests stand
// in for the network, git and the GitHub CLI.
type Wizard struct {
	P        *Prompter
	DataDir  string
	GamesDir string // default "illions"
	Now      func() time.Time

	LookupHost func(string) ([]string, error)
	LocalIPs   func() []string
	GitRemote  func() string
	RunGH      func(args ...string) (string, error) // nil if the GitHub CLI isn't installed
	Wiki       *wiki.Client                         // nil: don't fetch answers during setup
}

// Result says what setup did.
type Result struct {
	Site       *site.Site
	Password   string // set when a new admin password was made (shown once)
	GamesDirty bool   // game files changed
	Created    string // folder of a new game, if one was made
}

// NewWizard prepares a wizard with the real network, git and gh.
func NewWizard(p *Prompter, dataDir string) *Wizard {
	w := &Wizard{P: p, DataDir: dataDir, GamesDir: "illions", Now: time.Now,
		LookupHost: net.LookupHost, LocalIPs: localIPs, GitRemote: gitRemote}
	if _, err := exec.LookPath("gh"); err == nil {
		w.RunGH = func(args ...string) (string, error) {
			out, err := exec.Command("gh", args...).CombinedOutput()
			return strings.TrimSpace(string(out)), err
		}
	}
	return w
}

// Run walks through setup and saves site.xml.
func (w *Wizard) Run(ctx context.Context) (Result, error) {
	p := w.P
	existing, err := site.Load(w.DataDir)
	if err != nil && !errors.Is(err, site.ErrNotSetUp) {
		return Result{}, err
	}
	if existing != nil {
		w.GamesDir = existing.Games.Dir
		p.Say("\nillion is already set up (%s, games in %s).", describeMode(existing), existing.Games.Dir)
		switch p.Choose("What would you like to do?", []string{
			"Edit the current setup (hosting and game settings)",
			"Make a new illion",
			"Make a new admin password (and secret link)",
			"Nothing - leave it as it is",
		}, 0) {
		case 0:
			return w.full(ctx, existing)
		case 1:
			res := Result{Site: existing}
			dir, err := w.newGame(ctx, existing)
			res.Created, res.GamesDirty = dir, err == nil
			if err == nil {
				w.afterNewGame(existing)
			}
			return res, err
		case 2:
			admin, pw, err := site.NewAdmin()
			if err != nil {
				return Result{}, err
			}
			existing.Admin = admin
			return Result{Site: existing, Password: pw}, existing.Save()
		default:
			return Result{Site: existing}, nil
		}
	}
	p.Say("\nWelcome! Let's set up your illion. Press Enter to accept the [default] answer;")
	p.Say("pressing Enter all the way through publishes the sample game, Brazillion, on GitHub Pages.")
	return w.full(ctx, site.New(w.DataDir))
}

func describeMode(s *site.Site) string {
	switch s.Hosting.Mode {
	case site.HTTPS:
		return "HTTPS at https://" + s.Hosting.Domain
	case site.Proxy:
		return "behind a reverse proxy on " + s.Hosting.Addr
	default:
		return "GitHub Pages"
	}
}

func (w *Wizard) full(ctx context.Context, s *site.Site) (Result, error) {
	res := Result{Site: s}
	if err := w.hosting(s); err != nil {
		return res, err
	}
	if err := w.games(ctx, s, &res); err != nil {
		return res, err
	}
	if s.Admin.PasswordHash == "" {
		admin, pw, err := site.NewAdmin()
		if err != nil {
			return res, err
		}
		s.Admin, res.Password = admin, pw
	}
	if s.Hosting.Mode != site.Pages {
		w.P.Say("\nBackups: illion can commit and push your questions and answers to git every hour.")
		w.P.Say("Only do this with a PRIVATE repository - a public one shows tomorrow's answers to anyone.")
		if w.P.YesNo("Push changes to the git remote every hour?", s.Sync.Git == "push") {
			s.Sync.Git = "push"
		} else {
			s.Sync.Git = "off"
		}
	} else {
		s.Sync.Git = "off" // GitHub Actions is the writer in Pages mode
	}
	s.Games.Dir = w.GamesDir
	if err := w.markHosting(s); err != nil {
		return res, err
	}
	return res, s.Save()
}

// SelfHostedMarker sits next to the games folder (the repo root) when the
// game is self-hosted, telling the GitHub Pages workflow to stand down so
// the server is the only thing writing questions and answers.
const SelfHostedMarker = ".illion-self-hosted"

func (w *Wizard) markHosting(s *site.Site) error {
	path := filepath.Join(filepath.Dir(filepath.Clean(w.GamesDir)), SelfHostedMarker)
	if s.Hosting.Mode == site.Pages {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	return os.WriteFile(path, []byte("This game is self-hosted: the server schedules questions and fills answers,\n"+
		"so the GitHub Pages workflow does nothing. Delete this file (or run `illion setup`\n"+
		"and choose GitHub Pages) to publish on Pages again.\n"), 0o644)
}

// ------------------------------------------------------------- hosting

func (w *Wizard) hosting(s *site.Site) error {
	p := w.P
	p.Say("\n── 1. How will people play? ──")
	p.Say("GitHub Pages hosts the game for free as plain files, rebuilt every day by GitHub Actions.")
	p.Say("Its drawbacks:")
	p.Say("  • Today's answers are inside the site's files, so a curious player can look them up.")
	p.Say("  • Free Pages needs a public repository, which shows future questions and answers to anyone.")
	p.Say("  • No player data: no \"% of players\", no tiers that adjust to real answers, no midnight settling.")
	p.Say("  • The timer only runs in the browser.")
	p.Say("Hosting it yourself avoids all of that: answers stay on your server.")
	def := map[string]int{site.Pages: 0, site.Proxy: 1, site.HTTPS: 2}[s.Hosting.Mode]
	switch p.Choose("How should the game be hosted?", []string{
		"GitHub Pages (free, static - see the drawbacks above)",
		"On this machine, behind my own reverse proxy (nginx, Caddy, Apache, a tunnel…)",
		"On this machine, with automatic HTTPS from Let's Encrypt",
	}, def) {
	case 0:
		s.Hosting.Mode = site.Pages
		s.Hosting.Addr = "127.0.0.1:8080"
		return nil
	case 1:
		s.Hosting.Mode = site.Proxy
		port := 8080
		if _, portStr, err := net.SplitHostPort(s.Hosting.Addr); err == nil {
			fmt.Sscan(portStr, &port)
		}
		port = p.AskInt("Which local port should illion listen on? (your proxy forwards to it)", port, 1, 65535)
		host := "127.0.0.1"
		if p.YesNo("Is the proxy on another machine (listen on all interfaces, not just localhost)?", false) {
			host = "0.0.0.0"
		}
		s.Hosting.Addr = fmt.Sprintf("%s:%d", host, port)
		p.Say("  Point your proxy at http://127.0.0.1:%d and have it pass the X-Forwarded-Proto header.", port)
		return nil
	default:
		return w.https(s)
	}
}

var domainPattern = regexp.MustCompile(`^(?i)[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)

func (w *Wizard) https(s *site.Site) error {
	p := w.P
	s.Hosting.Mode = site.HTTPS
	for {
		d := strings.ToLower(strings.TrimSpace(p.Ask("Which domain will the game live at? (e.g. play.example.com)", s.Hosting.Domain)))
		d = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(d, "https://"), "http://"), "/")
		if domainPattern.MatchString(d) {
			s.Hosting.Domain = d
			break
		}
		p.Say("  That doesn't look like a domain name.")
	}
	p.Say("\nBefore the certificate can be issued, the domain has to point at this machine:")
	p.Say("  1. In your DNS provider, create an A record:  %s  →  this server's public IPv4 address", s.Hosting.Domain)
	p.Say("     (and an AAAA record for its IPv6 address, if it has one).")
	p.Say("  2. Make sure ports 80 and 443 are open in any firewall.")
	for {
		p.Ask("Press Enter once the DNS record is in place", "")
		ips, err := w.LookupHost(s.Hosting.Domain)
		if err != nil || len(ips) == 0 {
			p.Say("  %s doesn't resolve yet (DNS changes can take a few minutes).", s.Hosting.Domain)
			if p.YesNo("Check again?", true) {
				continue
			}
			break
		}
		p.Say("  %s points to %s.", s.Hosting.Domain, strings.Join(ips, ", "))
		if local := w.LocalIPs(); !overlaps(ips, local) {
			p.Say("  None of those addresses are on this machine (%s).", strings.Join(local, ", "))
			p.Say("  That's fine behind NAT or a cloud firewall that forwards to it; otherwise the certificate will fail.")
			if p.YesNo("Check again?", false) {
				continue
			}
		} else {
			p.Say("  ✓ That's this machine.")
		}
		break
	}
	s.Hosting.Email = p.Ask("An email for certificate notices (optional, sent only to Let's Encrypt)", s.Hosting.Email)
	p.Say("Let's Encrypt's Subscriber Agreement: https://letsencrypt.org/repository/")
	if !p.YesNo("Do you agree to it?", false) {
		return errors.New("automatic HTTPS needs the Let's Encrypt agreement - run setup again and choose another hosting option")
	}
	p.Say("  illion will need permission to use ports 80 and 443: `illion service install` sets that up on Linux.")
	return nil
}

func overlaps(a, b []string) bool {
	for _, x := range a {
		for _, y := range b {
			if x == y {
				return true
			}
		}
	}
	return false
}

func localIPs() []string {
	var out []string
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && !n.IP.IsLoopback() && !n.IP.IsLinkLocalUnicast() {
			out = append(out, n.IP.String())
		}
	}
	return out
}

// --------------------------------------------------------------- games

func (w *Wizard) games(ctx context.Context, s *site.Site, res *Result) error {
	p := w.P
	p.Say("\n── 2. Your game ──")
	dirs, _ := server.FindIllions(w.GamesDir)
	var dir string
	switch len(dirs) {
	case 0:
		// Nothing to choose from: make one.
		p.Say("There are no games in %s yet, so let's make one.", filepath.ToSlash(w.GamesDir))
		dir, err := w.newGame(ctx, s)
		res.Created, res.GamesDirty = dir, err == nil
		if err == nil {
			w.afterNewGame(s)
		}
		return err
	case 1:
		// Only one game: use it without asking.
		dir = dirs[0]
		if g, err := ReadGame(dir); err == nil {
			p.Say("Your game is %s %s (%s).", g.Emoji, g.Name, filepath.ToSlash(dir))
		}
		p.Say("(To add another illion later, run `illion setup` again.)")
	default:
		var options []string
		def := 0
		for i, d := range dirs {
			g, err := ReadGame(d)
			if err != nil {
				options = append(options, filepath.Base(d)+" (has errors)")
				continue
			}
			options = append(options, fmt.Sprintf("%s %s (%s)", g.Emoji, g.Name, filepath.ToSlash(d)))
			if filepath.Base(d) == "brazillion" {
				def = i
			}
		}
		dir = dirs[p.Choose("Which game do you want to set up?", options, def)]
	}
	if !p.YesNo("Change its settings (name, emoji, questions per day…)?", false) {
		return w.setPagesURL(s, dir, res)
	}
	g, err := ReadGame(dir)
	if err != nil {
		return err
	}
	w.askGame(&g, s)
	if err := ApplyGame(dir, g); err != nil {
		return err
	}
	res.GamesDirty = true
	return w.setPagesURL(s, dir, res)
}

func (w *Wizard) askGame(g *Game, s *site.Site) {
	p := w.P
	g.Name = strings.TrimSpace(p.Ask("Name", g.Name))
	g.Tagline = p.Ask("Tagline (shown on the start screen)", g.Tagline)
	g.Emoji = p.Ask("Logo emoji", g.Emoji)
	fav := g.Favicon
	if fav == "" {
		fav = "emoji"
	}
	if f := p.Ask("Browser-tab icon: \"emoji\" to use the logo emoji, or a path to a .png/.ico/.svg", fav); f == "emoji" {
		g.Favicon = ""
	} else {
		g.Favicon = f
	}
	g.PerDay = p.AskInt("Questions per day", g.PerDay, 1, 20)
	g.TimeLimit = p.AskInt("Seconds per question (0 = no timer)", g.TimeLimit, 0, 600)
	for {
		tz := p.Ask("Timezone - a new day starts at midnight here (e.g. America/Sao_Paulo, Europe/London)", g.Timezone)
		if _, err := time.LoadLocation(tz); err == nil {
			g.Timezone = tz
			break
		}
		p.Say("  Unknown timezone - use a name from https://en.wikipedia.org/wiki/List_of_tz_database_time_zones")
	}
	for {
		lang := p.Ask("Language of the game's buttons and messages ("+strings.Join(i18n.Languages(), ", ")+")", g.Lang)
		if i18n.Has(lang) {
			g.Lang = lang
			break
		}
		p.Say("  Built in: %s.", strings.Join(i18n.Languages(), ", "))
	}
	g.Wiki = strings.ToLower(p.Ask("Which language's Wikipedia should decide how rare answers are? (en, pt, es, de…)", g.Wiki))
	if s.Hosting.Mode == site.Proxy {
		g.URL = p.Ask("The public address players use (for share links, e.g. https://play.example.com/)", g.URL)
	}
	if s.Hosting.Mode == site.HTTPS {
		g.URL = "https://" + s.Hosting.Domain + "/"
	}
}

func (w *Wizard) newGame(ctx context.Context, s *site.Site) (string, error) {
	g := Game{Name: "Brazillion", Tagline: "Name something rare.", Emoji: "✨", PerDay: 3, TimeLimit: 30,
		Timezone: LocalTimezone(), Lang: "en", Wiki: "en"}
	for {
		w.askGame(&g, s)
		if content.Slugify(g.Name) == "" {
			w.P.Say("  The name needs at least one letter or digit.")
			continue
		}
		if dirs, _ := server.FindIllions(w.GamesDir); contains(dirs, filepath.Join(w.GamesDir, content.Slugify(g.Name))) {
			w.P.Say("  There's already a game called that in %s - pick another name.", w.GamesDir)
			continue
		}
		break
	}
	dir, err := NewGame(w.GamesDir, g, w.Now())
	if err != nil {
		return "", err
	}
	w.P.Say("\nCreated %s in %s with a sample question.", g.Name, filepath.ToSlash(dir))
	if w.Wiki != nil && w.P.YesNo("Look up its answers on Wikipedia now (needs internet)?", true) {
		rep, err := manage.Maintain(ctx, dir, manage.Options{Wiki: w.Wiki, Now: w.Now()})
		if err != nil {
			w.P.Say("  That didn't work (%v) - illion will try again when it starts.", err)
		} else {
			w.P.Say("  %s", rep)
		}
	}
	return dir, w.setPagesURL(s, dir, &Result{})
}

func (w *Wizard) afterNewGame(s *site.Site) {
	dirs, _ := server.FindIllions(w.GamesDir)
	if len(dirs) > 1 {
		w.P.Say("You now have %d games: each is served at /<name>/ with an index page at /.", len(dirs))
	}
	w.P.Say("Add questions any time with `illion questions add` or the admin page.")
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if filepath.Clean(x) == filepath.Clean(s) {
			return true
		}
	}
	return false
}

// ------------------------------------------------------------ GitHub Pages

var githubRemote = regexp.MustCompile(`github\.com[:/]([^/]+)/([^/]+?)(\.git)?/?$`)

func gitRemote() string {
	out, err := exec.Command("git", "remote", "get-url", "origin").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// PagesURL works out where GitHub Pages publishes a repository.
func PagesURL(remote string) (owner, repo, url string, ok bool) {
	m := githubRemote.FindStringSubmatch(strings.TrimSpace(remote))
	if m == nil {
		return "", "", "", false
	}
	owner, repo = m[1], m[2]
	if strings.EqualFold(repo, owner+".github.io") {
		return owner, repo, "https://" + strings.ToLower(owner) + ".github.io/", true
	}
	return owner, repo, "https://" + strings.ToLower(owner) + ".github.io/" + repo + "/", true
}

// setPagesURL sets the game's public URL when publishing on Pages, and
// offers to switch Pages on.
func (w *Wizard) setPagesURL(s *site.Site, dir string, res *Result) error {
	if s.Hosting.Mode != site.Pages {
		return nil
	}
	p := w.P
	owner, repo, base, ok := PagesURL(w.GitRemote())
	if !ok {
		p.Say("\nThis folder isn't a GitHub repository yet. Create one on github.com, then:")
		p.Say("  git remote add origin https://github.com/<you>/<repo>.git")
		p.Say("and run `illion setup` again so the game knows its address.")
		return nil
	}
	g, err := ReadGame(dir)
	if err != nil {
		return err
	}
	// `illion export --dir illions` puts a lone game at the root of the site,
	// and each of several games at <slug>/ under an index page.
	url := base
	if dirs, _ := server.FindIllions(w.GamesDir); len(dirs) > 1 {
		url = base + content.Slugify(g.Name) + "/"
	}
	if g.URL != url {
		g.URL = url
		if err := ApplyGame(dir, g); err != nil {
			return err
		}
		res.GamesDirty = true
	}
	p.Say("\nThe game will be published at %s", url)
	p.Say("To publish it:")
	p.Say("  1. On github.com: Settings → Pages → Source: \"GitHub Actions\".")
	p.Say("  2. Settings → Actions → General → Workflow permissions: \"Read and write permissions\".")
	p.Say("  3. Commit and push. The \"GitHub Pages\" workflow publishes on every push and every night,")
	p.Say("     and \"Daily questions\" schedules pool questions and fills their answers each morning.")
	if w.RunGH != nil && p.YesNo(fmt.Sprintf("Switch on GitHub Pages for %s/%s now with the GitHub CLI?", owner, repo), true) {
		out, err := w.RunGH("api", "-X", "POST", fmt.Sprintf("repos/%s/%s/pages", owner, repo), "-f", "build_type=workflow")
		if err != nil && strings.Contains(out, "already") {
			out, err = w.RunGH("api", "-X", "PUT", fmt.Sprintf("repos/%s/%s/pages", owner, repo), "-f", "build_type=workflow")
		}
		if err != nil {
			p.Say("  That didn't work (%s) - do step 1 by hand.", lastLine(out))
		} else {
			p.Say("  ✓ GitHub Pages is on, built by GitHub Actions.")
		}
	}
	return nil
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return s[i+1:]
	}
	return s
}
