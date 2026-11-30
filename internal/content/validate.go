package content

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/i18n"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/textnorm"
)

// Level is how serious an Issue is.
type Level int

const (
	Warning Level = iota
	Error
)

func (l Level) String() string {
	if l == Error {
		return "error"
	}
	return "warning"
}

// Issue is one validation finding.
type Issue struct {
	Level Level
	File  string // relative to the illion folder
	Msg   string
}

func (i Issue) String() string { return fmt.Sprintf("%s: %s: %s", i.Level, i.File, i.Msg) }

var (
	hexColor  = regexp.MustCompile(`^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{4}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)
	fontStack = regexp.MustCompile(`^[A-Za-z0-9 ,'"\-]+$`)
	idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9\-]*$`)
	project   = regexp.MustCompile(`^[a-z][a-z\-]*\.(wikipedia|wiktionary|wikiquote|wikivoyage|wikisource|wikibooks|wikinews|wikiversity)$`)
)

// Validate checks the illion for mistakes. today decides which days are
// still upcoming (and therefore must be complete).
func (ill *Illion) Validate(today string) []Issue {
	v := &validator{ill: ill, today: today}
	v.config()
	v.theme()
	v.questions()
	v.answers()
	return v.issues
}

type validator struct {
	ill    *Illion
	today  string
	issues []Issue
}

func (v *validator) add(l Level, file, format string, args ...any) {
	v.issues = append(v.issues, Issue{Level: l, File: file, Msg: fmt.Sprintf(format, args...)})
}

func (v *validator) config() {
	c := &v.ill.Config
	f := ConfigFile
	if strings.TrimSpace(c.Name) == "" {
		v.add(Error, f, "the game needs a name (name=\"...\")")
	}
	if strings.Contains(strings.ToLower(c.Name), "krillion") {
		v.add(Error, f, "please pick your own name - Krillion belongs to its creators")
	}
	if c.Start != "" && !validDate(c.Start) {
		v.add(Error, f, "start=%q is not a YYYY-MM-DD date", c.Start)
	}
	seen := map[string]bool{}
	elites, catchAll, normal := 0, false, 0
	for _, t := range c.Tiers {
		switch {
		case !idPattern.MatchString(t.ID):
			v.add(Error, f, "tier id %q must be lowercase letters, digits and dashes", t.ID)
		case seen[t.ID]:
			v.add(Error, f, "tier id %q is used twice", t.ID)
		}
		seen[t.ID] = true
		if t.Label == "" {
			v.add(Error, f, "tier %q needs a label", t.ID)
		}
		if t.Points <= 0 {
			v.add(Error, f, "tier %q needs points > 0", t.ID)
		}
		if t.MinRarity < 0 || t.MinRarity > 100 {
			v.add(Error, f, "tier %q minRarity must be between 0 and 100", t.ID)
		}
		if t.Elite {
			elites++
			continue
		}
		normal++
		if t.MinRarity == 0 {
			catchAll = true
		}
	}
	if normal == 0 {
		v.add(Error, f, "at least one non-elite tier is required")
	}
	if elites > 1 {
		v.add(Error, f, "only one tier can be elite")
	}
	if normal > 0 && !catchAll {
		v.add(Error, f, "one non-elite tier needs minRarity=\"0\" so the most popular answers have a tier")
	}

	r := c.Rarity
	if r.Curve > 2 {
		v.add(Error, f, "rarity curve=%v is too steep (use 0.3-1; 0.5 is a good default)", r.Curve)
	}
	for _, s := range r.Sources {
		switch {
		case s.Kind == "command" && strings.TrimSpace(s.Command) == "":
			v.add(Error, f, "rarity source kind=\"command\" needs command=\"...\" (e.g. python3 rarity.py)")
			continue
		case s.Kind == "http" && !strings.HasPrefix(s.URL, "http://") && !strings.HasPrefix(s.URL, "https://"):
			v.add(Error, f, "rarity source kind=\"http\" needs url=\"https://...\"")
			continue
		case s.Kind == "go" && s.Name == "":
			v.add(Error, f, "rarity source kind=\"go\" needs the name it was registered under")
			continue
		case s.Hook():
			if s.Weight < 0 {
				v.add(Error, f, "rarity source %s weight can't be negative", s.Key())
			}
			continue
		case s.Kind != "pageviews" && s.Kind != "clickstream":
			v.add(Error, f, "rarity source kind %q is not supported (use pageviews, clickstream, command, http or go)", s.Kind)
		}
		if !project.MatchString(s.Project) {
			v.add(Error, f, "rarity source project %q should look like en.wikipedia or pt.wikipedia", s.Project)
		}
		if s.Weight < 0 {
			v.add(Error, f, "rarity source %s weight can't be negative", s.Key())
		}
		if s.Kind == "clickstream" && !ClickstreamLanguage(s.Project) {
			v.add(Error, f, "Wikimedia only publishes clickstream data for %s Wikipedias, not %s",
				strings.Join(clickstreamLangs, "/"), s.Project)
		}
	}
	if r.Elite.Strategy != "sitelinks" && r.Elite.Strategy != "manual" {
		v.add(Error, f, "elite strategy %q is not supported (use sitelinks or manual)", r.Elite.Strategy)
	}
	if s := r.PlayerData.Settle; s != "midnight" && s != "live" {
		v.add(Error, f, "playerData settle=%q must be midnight or live", s)
	}
	if c.Rules.TimeLimit < 0 {
		v.add(Error, f, "timeLimit can't be negative")
	}
	if c.Rules.MaxAttempts < 0 {
		v.add(Error, f, "maxAttempts can't be negative (0 means unlimited)")
	}
	if c.Rules.MaxAttempts > 0 && c.Rules.MaxAttempts < c.Rules.AnswersPerQuestion {
		v.add(Error, f, "maxAttempts (%d) is lower than answersPerQuestion (%d)", c.Rules.MaxAttempts, c.Rules.AnswersPerQuestion)
	}
	if c.Rules.MaxAttempts == 0 && c.Rules.TimeLimit == 0 {
		v.add(Warning, f, "unlimited attempts with no timer: players can keep guessing until they hit something (they can still give up)")
	}
	if fb := c.Schedule.Fallback; fb != "rerun" && fb != "none" {
		v.add(Error, f, "schedule fallback=%q must be rerun or none", fb)
	}
	if !i18n.Has(c.UI.Lang) {
		v.add(Warning, f, "no built-in translation for ui lang=%q (have %s) - English is used for anything you don't override with <text>",
			c.UI.Lang, strings.Join(i18n.Languages(), ", "))
	}
	for _, t := range c.UI.Texts {
		if !i18n.Known(t.Key) {
			v.add(Warning, f, "<text key=%q> isn't an interface string, so it does nothing", t.Key)
		}
	}
}

var clickstreamLangs = []string{"de", "en", "es", "fa", "fr", "it", "ja", "pl", "pt", "ru", "zh"}

// ClickstreamLanguage reports whether Wikimedia publishes clickstream dumps
// for a project.
func ClickstreamLanguage(project string) bool {
	lang, kind, _ := strings.Cut(project, ".")
	if kind != "wikipedia" {
		return false
	}
	for _, l := range clickstreamLangs {
		if l == lang {
			return true
		}
	}
	return false
}

func (v *validator) theme() {
	t := &v.ill.Theme
	f := ThemeFile
	for name, p := range map[string]Palette{"light": t.Light, "dark": t.Dark} {
		for _, kv := range p.Fields() {
			if !hexColor.MatchString(kv[1]) {
				v.add(Error, f, "%s colour %s=%q must be a hex colour like #1a2b3c", name, kv[0], kv[1])
			}
		}
	}
	for _, s := range []string{t.Fonts.Heading, t.Fonts.Body} {
		if !fontStack.MatchString(s) {
			v.add(Error, f, "font stack %q may only contain letters, digits, spaces, commas, quotes and dashes", s)
		}
	}
	if t.Fonts.Import != "" && !strings.HasPrefix(t.Fonts.Import, "https://") {
		v.add(Error, f, "font import must be an https:// URL")
	}
	if f := t.Logo.Favicon; f != "" {
		ext := strings.ToLower(filepath.Ext(f))
		switch {
		case strings.Contains(f, "..") || filepath.IsAbs(f):
			v.add(Error, ThemeFile, "favicon must be a path inside the illion folder")
		case ext != ".png" && ext != ".ico" && ext != ".svg":
			v.add(Error, ThemeFile, "favicon should be a .png, .ico or .svg file")
		default:
			if _, err := os.Stat(filepath.Join(v.ill.Dir, f)); err != nil {
				v.add(Error, ThemeFile, "favicon %q not found", f)
			}
		}
	}
	if t.Logo.Image != "" {
		if strings.Contains(t.Logo.Image, "..") || filepath.IsAbs(t.Logo.Image) {
			v.add(Error, f, "logo image must be a path inside the illion folder")
		} else if _, err := os.Stat(filepath.Join(v.ill.Dir, t.Logo.Image)); err != nil {
			v.add(Error, f, "logo image %q not found", t.Logo.Image)
		}
	}
	for _, tt := range t.Tiers {
		if _, ok := v.ill.Config.TierByID(tt.ID); !ok {
			v.add(Warning, f, "theme styles tier %q, which illion.xml doesn't define", tt.ID)
		}
		if tt.Color != "" && !hexColor.MatchString(tt.Color) {
			v.add(Error, f, "tier %q colour %q must be a hex colour", tt.ID, tt.Color)
		}
	}
}

func (v *validator) questions() {
	f := QuestionsName
	seenDates := map[string]bool{}
	for _, d := range v.ill.Questions.Days {
		if !validDate(d.Date) {
			v.add(Error, f, "day date %q is not a YYYY-MM-DD date", d.Date)
			continue
		}
		if seenDates[d.Date] {
			v.add(Error, f, "%s is scheduled twice", d.Date)
		}
		seenDates[d.Date] = true
		if len(d.Questions) == 0 {
			v.add(Error, f, "%s has no questions", d.Date)
		}
		ids := map[string]bool{}
		for _, q := range d.Questions {
			if ids[q.ID] {
				v.add(Error, f, "%s: question id %q is used twice", d.Date, q.ID)
			}
			ids[q.ID] = true
			v.question(d.Date, q, d.Date >= v.today)
		}
		if _, ok := v.ill.Answers[d.Date]; !ok {
			switch {
			case d.Date == v.today:
				v.add(Error, f, "%s is today but has no answers - run `illion autofill --date %s`", d.Date, d.Date)
			case d.Date > v.today:
				v.add(Warning, f, "%s has no answers yet - run `illion autofill`", d.Date)
			}
		}
	}
	poolIDs := map[string]bool{}
	for _, q := range v.ill.Questions.Pool {
		if poolIDs[q.ID] {
			v.add(Error, f, "pool: question id %q is used twice", q.ID)
		}
		poolIDs[q.ID] = true
		v.question("pool", q, true)
		if pa := v.ill.PoolAnswers; (pa == nil || pa.Question(q.ID) == nil) && len(q.Candidates)+len(q.Sources) == 0 {
			v.add(Warning, f, "pool/%s has no answers and no <candidates> to autofill from", q.ID)
		}
	}
	if v.today != "" {
		tomorrow := addDays(v.today, 1)
		fallback := ""
		if v.ill.Config.Schedule.Fallback == "rerun" {
			fallback = " (past questions will be rerun)"
		}
		for _, d := range []string{v.today, tomorrow} {
			if !seenDates[d] {
				v.add(Warning, f, "nothing is scheduled for %s%s - add a <day> or run `illion schedule`", d, fallback)
			}
		}
	}
}

func (v *validator) question(where string, q Question, upcoming bool) {
	f := QuestionsName
	if !idPattern.MatchString(q.ID) {
		v.add(Error, f, "%s: question id %q must be lowercase letters, digits and dashes", where, q.ID)
	}
	if q.Prompt == "" {
		v.add(Error, f, "%s/%s has no prompt", where, q.ID)
	}
	for _, s := range q.Sources {
		if s.Kind != "wikipedia-category" {
			v.add(Error, f, "%s/%s: source kind %q is not supported", where, q.ID, s.Kind)
		}
	}
	if !upcoming || len(q.Contexts) > 0 || (len(q.Candidates) == 0 && len(q.Sources) == 0) {
		return
	}
	for _, s := range v.ill.Config.Rarity.Sources {
		if s.Kind == "clickstream" {
			v.add(Warning, f, "%s/%s has no <context> article, so the clickstream source can't score it", where, q.ID)
			return
		}
	}
}

func (v *validator) answers() {
	_, hasElite := v.ill.Config.EliteTier()
	for date, af := range v.ill.Answers {
		f := filepath.ToSlash(filepath.Join(AnswersDir, date+".xml"))
		day, ok := v.ill.Day(date)
		if !ok {
			v.add(Warning, f, "no day %s in questions.xml, so these answers are never used", date)
			continue
		}
		upcoming := date >= v.today
		for _, q := range day.Questions {
			if af.Question(q.ID) == nil {
				v.add(Error, f, "question %q has no answers", q.ID)
			}
		}
		unreviewed := 0
		for _, aq := range af.Questions {
			known := false
			for _, q := range day.Questions {
				known = known || q.ID == aq.ID
			}
			if !known {
				v.add(Warning, f, "question %q isn't in questions.xml for %s", aq.ID, date)
			}
			if len(aq.Answers) == 0 {
				v.add(Error, f, "question %q has no valid answers", aq.ID)
			}
			ids := map[string]bool{}
			keys := map[string]string{} // key -> answer name
			elites := 0
			for _, a := range aq.Answers {
				where := aq.ID + "/" + a.ID
				if a.ID == "" || ids[a.ID] {
					v.add(Error, f, "%s: answer ids must be present and unique", where)
				}
				ids[a.ID] = true
				if a.Name == "" {
					v.add(Error, f, "%s has no <name>", where)
				}
				t, ok := v.ill.Config.TierByID(a.Tier)
				if !ok {
					v.add(Error, f, "%s: unknown tier %q", where, a.Tier)
				}
				if a.Share < 0 || a.Share > 1 {
					v.add(Error, f, "%s: share must be between 0 and 1", where)
				}
				if !a.Reviewed && !a.Locked {
					unreviewed++
				}
				if ok && t.Elite {
					elites++
					if a.Note == "" && upcoming {
						v.add(Warning, f, "%s is elite but has no <note> saying why it's worth knowing", where)
					}
				}
				for _, k := range answerKeys(a.Name, a.Aliases) {
					if other, dup := keys[k]; dup && other != a.Name {
						v.add(Warning, f, "%s: %q matches both %q and %q - players will be asked which they meant", aq.ID, k, other, a.Name)
					}
					keys[k] = a.Name
				}
			}
			for _, w := range aq.Wrong {
				if w.Name == "" {
					v.add(Error, f, "%s: a <wrong> entry has no <name>", aq.ID)
				}
				for _, k := range answerKeys(w.Name, w.Aliases) {
					if other, dup := keys[k]; dup {
						v.add(Error, f, "%s: %q is listed as both valid (%s) and wrong", aq.ID, k, other)
					}
				}
			}
			if hasElite && elites > v.ill.Config.Rarity.Elite.Max {
				v.add(Warning, f, "%s has %d elite answers (max is %d) - elite should stay special", aq.ID, elites, v.ill.Config.Rarity.Elite.Max)
			}
		}
		if unreviewed > 0 && upcoming {
			v.add(Warning, f, "%d answers not reviewed yet", unreviewed)
		}
	}
}

func answerKeys(name string, aliases []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range append([]string{name}, aliases...) {
		k := textnorm.Key(s)
		if k != "" && !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	return out
}

func validDate(s string) bool {
	_, err := time.Parse(DateLayout, s)
	return err == nil
}

func addDays(date string, n int) string {
	t, err := time.Parse(DateLayout, date)
	if err != nil {
		return ""
	}
	return t.AddDate(0, 0, n).Format(DateLayout)
}

// IsHexColor reports whether s is a #rgb / #rrggbb(aa) colour.
func IsHexColor(s string) bool { return hexColor.MatchString(s) }

// IsFontStack reports whether s is a safe CSS font-family list.
func IsFontStack(s string) bool { return fontStack.MatchString(s) }

// HasErrors reports whether any issue is an error.
func HasErrors(issues []Issue) bool {
	for _, i := range issues {
		if i.Level == Error {
			return true
		}
	}
	return false
}
