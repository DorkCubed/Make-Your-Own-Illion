// Package autofill drafts answers/<date>.xml from questions.xml.
//
// For every question it gathers the candidate answers, looks each one up on
// Wikipedia, measures how often people read about it (median monthly
// pageviews), turns that into an estimated share of players who'd say it,
// and assigns a tier. Obscure answers that are still widely notable (covered
// by many language editions) are suggested for the elite tier.
//
// Everything it writes is a draft: answers start with reviewed="false" and
// the creator checks them. Human decisions always win - reviewed answers
// keep their tier and locked answers are never touched.
package autofill

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/content"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/game"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/match"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/textnorm"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/wiki"
)

// Wiki is the subset of the Wikimedia client autofill needs (faked in tests).
type Wiki interface {
	Resolve(ctx context.Context, titles []string) (map[string]wiki.Page, error)
	MedianMonthlyViews(ctx context.Context, title string, months int, now time.Time) (int64, error)
	Sitelinks(ctx context.Context, ids []string) (map[string]int, error)
	CategoryMembers(ctx context.Context, category string) ([]string, error)
}

// Options controls a run.
type Options struct {
	Dates   []string  // days to fill
	Refresh bool      // re-score questions that already have answers
	Now     time.Time // for pageview windows and the "generated" stamp
	Log     io.Writer
}

// Result summarises one day.
type Result struct {
	Date     string
	Written  bool
	Filled   []string // question ids that were (re)scored
	Warnings []string
}

// Run fills the requested days and writes their answers files.
func Run(ctx context.Context, ill *content.Illion, w Wiki, opts Options) ([]Result, error) {
	if ill.Config.Rarity.Source == "manual" {
		return nil, fmt.Errorf("illion.xml says rarity source=\"manual\" - write answers by hand or switch to wikimedia-pageviews")
	}
	if opts.Now.IsZero() {
		opts.Now = time.Now()
	}
	if opts.Log == nil {
		opts.Log = io.Discard
	}
	f := &filler{ill: ill, wiki: w, opts: opts, tiers: game.NewTiers(&ill.Config)}
	var results []Result
	for _, date := range opts.Dates {
		r, err := f.day(ctx, date)
		if err != nil {
			return results, fmt.Errorf("%s: %w", date, err)
		}
		results = append(results, r)
	}
	return results, nil
}

type filler struct {
	ill   *content.Illion
	wiki  Wiki
	opts  Options
	tiers *game.Tiers
}

type candidate struct {
	name    string
	wiki    string
	aliases []string
}

func (f *filler) day(ctx context.Context, date string) (Result, error) {
	res := Result{Date: date}
	day, ok := f.ill.Day(date)
	if !ok {
		res.Warnings = append(res.Warnings, "nothing scheduled")
		return res, nil
	}
	af := f.ill.Answers[date]
	if af == nil {
		af = &content.AnswersFile{Date: date}
	}
	for _, q := range day.Questions {
		existing := af.Question(q.ID)
		if existing != nil && !f.opts.Refresh {
			continue
		}
		cands, warns, err := f.candidates(ctx, q)
		res.Warnings = append(res.Warnings, warns...)
		if err != nil {
			return res, err
		}
		if len(cands) == 0 {
			if existing == nil {
				res.Warnings = append(res.Warnings, q.ID+": no <candidates> or <source> - write its answers by hand")
			}
			continue
		}
		fmt.Fprintf(f.opts.Log, "  %s/%s: scoring %d candidates\n", date, q.ID, len(cands))
		aq, warns, err := f.question(ctx, q, existing, cands)
		res.Warnings = append(res.Warnings, warns...)
		if err != nil {
			return res, err
		}
		if existing != nil {
			*existing = aq
		} else {
			af.Questions = append(af.Questions, aq)
		}
		res.Filled = append(res.Filled, q.ID)
	}
	if len(res.Filled) == 0 {
		return res, nil
	}
	// Keep questions in questions.xml order.
	order := map[string]int{}
	for i, q := range day.Questions {
		order[q.ID] = i
	}
	sort.SliceStable(af.Questions, func(i, j int) bool { return order[af.Questions[i].ID] < order[af.Questions[j].ID] })
	af.Generated = f.opts.Now.UTC().Format(time.RFC3339)
	af.Source = f.ill.Config.Rarity.Source
	if err := f.ill.WriteAnswers(af); err != nil {
		return res, err
	}
	f.ill.Answers[date] = af
	res.Written = true
	return res, nil
}

// candidates gathers the answer set from <candidates> and <source>s.
func (f *filler) candidates(ctx context.Context, q content.Question) ([]candidate, []string, error) {
	var out []candidate
	var warns []string
	seen := map[string]bool{}
	add := func(c candidate) {
		k := textnorm.Key(c.name)
		if k == "" || seen[k] {
			return
		}
		seen[k] = true
		if c.wiki == "" {
			c.wiki = c.name
		}
		out = append(out, c)
	}
	for _, c := range q.Candidates {
		add(candidate{name: c.Name, wiki: c.Wiki, aliases: c.AliasList()})
	}
	for _, s := range q.Sources {
		if s.Kind != "wikipedia-category" {
			continue
		}
		titles, err := f.wiki.CategoryMembers(ctx, s.Name)
		if err != nil {
			return nil, warns, err
		}
		if len(titles) == 0 {
			warns = append(warns, fmt.Sprintf("%s: category %q is empty or missing", q.ID, s.Name))
		}
		for _, t := range titles {
			add(candidate{name: stripDisambiguator(t), wiki: t})
		}
	}
	return out, warns, nil
}

type scored struct {
	answer *content.Answer
	page   wiki.Page
	views  int64
	links  int
	ok     bool // we have signals for it
	auto   bool // autofill may change its tier
}

func (f *filler) question(ctx context.Context, q content.Question, existing *content.AnswerQuestion, cands []candidate) (content.AnswerQuestion, []string, error) {
	var warns []string
	aq := content.AnswerQuestion{ID: q.ID}
	prev := map[string]content.Answer{}
	if existing != nil {
		aq.Wrong = existing.Wrong
		for _, a := range existing.Answers {
			prev[a.ID] = a
		}
	}

	// 1. Look every candidate up on Wikipedia.
	var titles []string
	for _, c := range cands {
		titles = append(titles, c.wiki)
	}
	pages, err := f.wiki.Resolve(ctx, titles)
	if err != nil {
		return aq, warns, err
	}

	// 2. Build (or carry over) an answer per candidate.
	var items []*scored
	used := map[string]bool{}
	for _, c := range cands {
		id := content.Slugify(c.name)
		a, had := prev[id]
		used[id] = true
		if !had {
			a = content.Answer{ID: id, Name: c.name}
		}
		a.Aliases = mergeAliases(a.Aliases, c.aliases)
		it := &scored{page: pages[c.wiki], auto: !a.Reviewed && !a.Locked}
		switch {
		case it.page.Missing:
			warns = append(warns, fmt.Sprintf("%s: no Wikipedia article %q for %q - set wiki=\"...\" on the candidate", q.ID, c.wiki, c.name))
		case it.page.Disambiguation:
			warns = append(warns, fmt.Sprintf("%s: %q is a disambiguation page - point wiki=\"...\" at the right article", q.ID, c.wiki))
		default:
			it.ok = true
			if !a.Locked {
				a.Wiki = it.page.Title
			}
		}
		aa := a
		it.answer = &aa
		items = append(items, it)
	}
	// Answers a human added straight to answers.xml stay; stale unreviewed
	// drafts whose candidate was removed from questions.xml go.
	if existing != nil {
		for _, a := range existing.Answers {
			if used[a.ID] || (!a.Reviewed && !a.Locked) {
				continue
			}
			aa := a
			items = append(items, &scored{answer: &aa})
		}
	}

	// 3. Pageviews (a few at a time - be gentle with the API).
	if err := f.fetchViews(ctx, items); err != nil {
		return aq, warns, err
	}

	// 4. Sitelinks for the elite heuristic.
	var qids []string
	for _, it := range items {
		if it.ok && it.page.WikidataID != "" {
			qids = append(qids, it.page.WikidataID)
		}
	}
	links, err := f.wiki.Sitelinks(ctx, qids)
	if err != nil {
		return aq, warns, err
	}
	for _, it := range items {
		if it.ok {
			it.links = links[it.page.WikidataID]
			if !it.answer.Locked {
				it.answer.Signals = &content.Signals{Views: it.views, Sitelinks: it.links}
			}
		}
	}

	// 5. Shares and tiers.
	var total int64
	for _, it := range items {
		if it.ok {
			total += it.views
		}
	}
	rarest := f.rarestTier()
	for _, it := range items {
		a := it.answer
		if a.Locked {
			continue
		}
		if it.ok && total > 0 {
			a.Share = float64(it.views) / float64(total)
		}
		if !it.auto {
			continue
		}
		if it.ok && total > 0 {
			a.Tier = f.tiers.ForShare(a.Share).ID
		} else {
			a.Tier = rarest
			a.Share = 0
		}
	}
	f.promoteElite(items)

	// 6. Redirects become aliases, unless they'd collide with another answer.
	taken := map[string]string{}
	for _, it := range items {
		for _, k := range keysOf(it.answer.Name, it.answer.Aliases) {
			taken[k] = it.answer.ID
		}
	}
	for _, w := range aq.Wrong {
		for _, k := range keysOf(w.Name, w.Aliases) {
			taken[k] = "wrong"
		}
	}
	for _, it := range items {
		if !it.ok || it.answer.Locked {
			continue
		}
		it.answer.Aliases = addRedirectAliases(it.answer, it.page.Redirects, taken)
	}

	// Most common first: easiest to review top-down.
	sort.SliceStable(items, func(i, j int) bool { return items[i].answer.Share > items[j].answer.Share })
	for _, it := range items {
		aq.Answers = append(aq.Answers, *it.answer)
	}
	return aq, warns, nil
}

func (f *filler) fetchViews(ctx context.Context, items []*scored) error {
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var firstErr error
	for _, it := range items {
		if !it.ok {
			continue
		}
		wg.Add(1)
		go func(it *scored) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			v, err := f.wiki.MedianMonthlyViews(ctx, it.page.Title, f.ill.Config.Rarity.Months, f.opts.Now)
			mu.Lock()
			defer mu.Unlock()
			if err != nil && firstErr == nil {
				firstErr = err
			}
			it.views = v
		}(it)
	}
	wg.Wait()
	return firstErr
}

// promoteElite suggests elite answers: obscure (share at or below the elite
// tier's maxShare) yet covered by many language editions of Wikipedia - i.e.
// there's a reason to know them. Capped per question so elite stays special.
func (f *filler) promoteElite(items []*scored) {
	rule := f.ill.Config.Rarity.Elite
	elite, ok := f.tiers.Elite()
	if !ok || rule.Strategy != "sitelinks" {
		return
	}
	count := 0
	var all []int
	var pool []*scored
	for _, it := range items {
		if it.ok {
			all = append(all, it.links)
		}
		if it.answer.Tier == elite.ID && !it.auto {
			count++ // a human already chose this one
		}
		if it.auto && it.ok && it.answer.Share <= elite.MaxShare {
			pool = append(pool, it)
		}
	}
	median := medianInt(all)
	sort.SliceStable(pool, func(i, j int) bool {
		if pool[i].links != pool[j].links {
			return pool[i].links > pool[j].links
		}
		return pool[i].answer.Share < pool[j].answer.Share
	})
	for _, it := range pool {
		if count >= rule.Max {
			break
		}
		if it.links >= rule.MinSitelinks && it.links >= median {
			it.answer.Tier = elite.ID
			count++
		}
	}
}

func (f *filler) rarestTier() string {
	rarest := ""
	lowest := 2.0
	for _, t := range f.ill.Config.Tiers {
		if !t.Elite && t.MinShare < lowest {
			lowest, rarest = t.MinShare, t.ID
		}
	}
	return rarest
}

// Redirects containing these words are almost never something a player types
// ("List of Flamengo transfers", "Flag of Botafogo", "São Paulo FC kits").
var noiseWords = map[string]bool{
	"list": true, "lists": true, "flag": true, "history": true, "kit": true, "kits": true,
	"transfers": true, "roster": true, "squad": true, "squads": true, "managers": true,
	"chairmen": true, "presidents": true, "players": true, "seasons": true, "season": true,
	"youth": true, "academy": true, "feminino": true, "femenino": true, "women": true,
	"womens": true, "reserves": true, "stadium": true, "records": true, "statistics": true,
	"honours": true, "honors": true, "fans": true, "supporters": true, "career": true,
	"discography": true, "filmography": true, "awards": true, "results": true,
}

// addRedirectAliases turns redirect titles into aliases. A redirect only
// becomes an alias if it shares a word with the answer's name (so the
// redirects of a context article like "1958 FIFA World Cup final" don't leak
// onto "Sweden"), isn't noise, isn't something the matcher would already
// accept (typo redirects), and doesn't make another answer ambiguous.
func addRedirectAliases(a *content.Answer, redirects []string, taken map[string]string) []string {
	const maxAuto = 6
	sort.SliceStable(redirects, func(i, j int) bool { return len(redirects[i]) < len(redirects[j]) })
	out := a.Aliases
	nameWords := map[string]bool{}
	for _, w := range strings.Fields(textnorm.Key(a.Name)) {
		nameWords[w] = true
	}
	known := func() *match.Matcher {
		return match.New([]match.Entry{{ID: a.ID, Name: a.Name, Aliases: out}})
	}
	m := known()
	added := 0
	for _, r := range redirects {
		if added >= maxAuto {
			break
		}
		if strings.ContainsAny(r, "():/#.0123456789") || len(r) > 40 || len(strings.Fields(r)) > 5 {
			continue
		}
		k := textnorm.Key(r)
		if len(k) < 3 {
			continue
		}
		shares, noisy := false, false
		for _, w := range strings.Fields(k) {
			shares = shares || nameWords[w]
			noisy = noisy || noiseWords[w]
		}
		if !shares || noisy {
			continue
		}
		if owner, ok := taken[k]; ok && owner != a.ID {
			continue
		}
		if m.Match(r).Kind == match.Match { // already understood; adds nothing
			continue
		}
		taken[k] = a.ID
		out = append(out, r)
		m = known()
		added++
	}
	return out
}

func mergeAliases(have, add []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range append(append([]string{}, have...), add...) {
		k := textnorm.Key(s)
		if k != "" && !seen[k] {
			seen[k] = true
			out = append(out, s)
		}
	}
	return out
}

func keysOf(name string, aliases []string) []string {
	var out []string
	for _, s := range append([]string{name}, aliases...) {
		if k := textnorm.Key(s); k != "" {
			out = append(out, k)
		}
	}
	return out
}

// stripDisambiguator: "Ronaldo (Brazilian footballer)" -> "Ronaldo".
func stripDisambiguator(title string) string {
	if i := strings.LastIndex(title, " ("); i > 0 && strings.HasSuffix(title, ")") {
		return title[:i]
	}
	return title
}

func medianInt(xs []int) int {
	if len(xs) == 0 {
		return 0
	}
	s := append([]int{}, xs...)
	sort.Ints(s)
	return s[len(s)/2]
}
