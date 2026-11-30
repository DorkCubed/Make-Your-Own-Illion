// Package autofill drafts answers/<date>.xml from questions.xml.
//
// For every question it gathers the candidate answers and looks each one up
// on Wikipedia. Each rarity source in illion.xml then measures every answer:
//
//   - pageviews: median monthly views of the answer's article, on any
//     Wikimedia project (titles on other languages come from Wikidata)
//   - clickstream: clicks from the question's <context> article to the
//     answer's article - popularity in context
//
// Each source's numbers become shares within the question, the shares are
// averaged by weight, and each answer's rarity (the % of players who'd give
// a more popular answer) picks its tier. Obscure answers that are still
// covered by many language editions are suggested for the elite tier.
//
// Everything it writes is a draft: answers start with reviewed="false" and
// the creator checks them. Human decisions always win - reviewed answers
// keep their tier and locked answers are never touched.
package autofill

import (
	"context"
	"fmt"
	"io"
	"math"
	"slices"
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
	Resolve(ctx context.Context, project string, titles []string) (map[string]wiki.Page, error)
	MedianMonthlyViews(ctx context.Context, project, title string, months int, now time.Time) (int64, error)
	Sitelinks(ctx context.Context, ids []string) (map[string]wiki.Sitelinks, error)
	CategoryMembers(ctx context.Context, project, category string) ([]string, error)
	Clickstream(ctx context.Context, project string, contexts []string, now time.Time) (map[string]map[string]int64, error)
}

// Options controls a run.
type Options struct {
	Dates   []string  // days to fill
	Refresh bool      // re-score questions that already have answers
	Only    []string  // if set, only these question ids
	Now     time.Time // for data windows and the "generated" stamp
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
	f, err := newFiller(ill, w, opts)
	if err != nil {
		return nil, err
	}
	var targets []*target
	var results []Result
	for _, date := range f.opts.Dates {
		t, ok := f.dayTarget(date)
		if !ok {
			results = append(results, Result{Date: date, Warnings: []string{"nothing scheduled"}})
			continue
		}
		targets = append(targets, t)
	}
	if err := f.prefetchClickstream(ctx, targets); err != nil {
		return nil, err
	}
	for _, t := range targets {
		r, err := f.fill(ctx, t)
		if err != nil {
			return results, fmt.Errorf("%s: %w", t.label, err)
		}
		results = append(results, r)
	}
	return results, nil
}

// RunPool fills <pool> questions that have no answers yet (all of them with
// Refresh), writing answers/pool.xml. When a pool question is scheduled its
// answers move with it, so it's playable straight away.
func RunPool(ctx context.Context, ill *content.Illion, w Wiki, opts Options) (Result, error) {
	f, err := newFiller(ill, w, opts)
	if err != nil {
		return Result{}, err
	}
	t := f.poolTarget()
	if err := f.prefetchClickstream(ctx, []*target{t}); err != nil {
		return Result{}, err
	}
	return f.fill(ctx, t)
}

func newFiller(ill *content.Illion, w Wiki, opts Options) (*filler, error) {
	if ill.Config.Rarity.Manual {
		return nil, fmt.Errorf("illion.xml says <rarity manual=\"true\"> - write answers by hand, or remove manual to use Wikimedia")
	}
	if opts.Now.IsZero() {
		opts.Now = time.Now()
	}
	if opts.Log == nil {
		opts.Log = io.Discard
	}
	return &filler{ill: ill, wiki: w, opts: opts, tiers: game.NewTiers(&ill.Config),
		primary: ill.Config.PrimaryProject(), clicks: map[string]map[string]map[string]int64{}}, nil
}

type filler struct {
	ill     *content.Illion
	wiki    Wiki
	opts    Options
	tiers   *game.Tiers
	primary string
	clicks  map[string]map[string]map[string]int64 // project -> context -> article -> clicks
	label   string                                 // the date (or "pool") being filled
}

type candidate struct {
	name    string
	wiki    string
	aliases []string
}

// target is a group of questions that share one answers file: a day, or
// the pool.
type target struct {
	label string
	all   []content.Question
	af    *content.AnswersFile
	store func(*content.AnswersFile)
}

func (f *filler) dayTarget(date string) (*target, bool) {
	day, ok := f.ill.Day(date)
	if !ok {
		return nil, false
	}
	af := f.ill.Answers[date]
	if af == nil {
		af = &content.AnswersFile{Date: date}
	}
	return &target{label: date, all: day.Questions, af: af,
		store: func(af *content.AnswersFile) { f.ill.Answers[date] = af }}, true
}

func (f *filler) poolTarget() *target {
	af := f.ill.PoolAnswers
	if af == nil {
		af = &content.AnswersFile{Date: content.PoolDate}
	}
	return &target{label: content.PoolDate, all: f.ill.Questions.Pool, af: af,
		store: func(af *content.AnswersFile) { f.ill.PoolAnswers = af }}
}

// pending lists the questions a run will (re)score.
func (f *filler) pending(t *target) []content.Question {
	var out []content.Question
	for _, q := range t.all {
		if t.af.Question(q.ID) != nil && !f.opts.Refresh {
			continue
		}
		if len(f.opts.Only) > 0 && !slices.Contains(f.opts.Only, q.ID) {
			continue
		}
		out = append(out, q)
	}
	return out
}

func (f *filler) fill(ctx context.Context, t *target) (Result, error) {
	res := Result{Date: t.label}
	f.label = t.label
	af := t.af
	for _, q := range f.pending(t) {
		existing := af.Question(q.ID)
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
		fmt.Fprintf(f.opts.Log, "  %s/%s: scoring %d candidates\n", t.label, q.ID, len(cands))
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
	order := map[string]int{}
	for i, q := range t.all {
		order[q.ID] = i
	}
	sort.SliceStable(af.Questions, func(i, j int) bool { return order[af.Questions[i].ID] < order[af.Questions[j].ID] })
	af.Generated = f.opts.Now.UTC().Format(time.RFC3339)
	var kinds []string
	for _, s := range f.ill.Config.Rarity.Sources {
		kinds = append(kinds, s.Key())
	}
	af.Source = strings.Join(kinds, " ")
	if err := f.ill.WriteAnswers(af); err != nil {
		return res, err
	}
	t.store(af)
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
		titles, err := f.wiki.CategoryMembers(ctx, f.primary, s.Name)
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
	links  wiki.Sitelinks
	values map[string]float64 // source key -> value
	titles map[string]string  // source key -> title used
	share  float64
	ok     bool // we found its article
	hooked bool // a user-written source scored it
	auto   bool // autofill may change its tier
}

// has reports whether any source could measure the answer.
func (it *scored) has() bool { return it.ok || it.hooked }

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

	// 1. Look every candidate (and the context articles) up on the primary wiki.
	var titles []string
	for _, c := range cands {
		titles = append(titles, c.wiki)
	}
	pages, err := f.wiki.Resolve(ctx, f.primary, append(titles, q.Contexts...))
	if err != nil {
		return aq, warns, err
	}

	// 2. Build (or carry over) an answer per candidate.
	var items []*scored
	used := map[string]bool{}
	var qids []string
	for _, c := range cands {
		id := content.Slugify(c.name)
		a, had := prev[id]
		used[id] = true
		if !had {
			a = content.Answer{ID: id, Name: c.name}
		}
		a.Aliases = mergeAliases(a.Aliases, c.aliases)
		it := &scored{page: pages[c.wiki], auto: !a.Reviewed && !a.Locked, values: map[string]float64{}, titles: map[string]string{}}
		switch {
		case it.page.Missing:
			warns = append(warns, fmt.Sprintf("%s: no %s article %q for %q - set wiki=\"...\" on the candidate", q.ID, f.primary, c.wiki, c.name))
		case it.page.Disambiguation:
			warns = append(warns, fmt.Sprintf("%s: %q is a disambiguation page - point wiki=\"...\" at the right article", q.ID, c.wiki))
		default:
			it.ok = true
			if !a.Locked {
				a.Wiki = it.page.Title
			}
			if it.page.WikidataID != "" {
				qids = append(qids, it.page.WikidataID)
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
	var ctxPages []wiki.Page
	for _, t := range q.Contexts {
		p := pages[t]
		if p.Missing {
			warns = append(warns, fmt.Sprintf("%s: context article %q not found on %s", q.ID, t, f.primary))
			continue
		}
		ctxPages = append(ctxPages, p)
		if p.WikidataID != "" {
			qids = append(qids, p.WikidataID)
		}
	}

	// 3. Wikidata: notability, and titles on the other projects.
	links, err := f.wiki.Sitelinks(ctx, qids)
	if err != nil {
		return aq, warns, err
	}
	for _, it := range items {
		if it.ok {
			it.links = links[it.page.WikidataID]
		}
	}

	// 4. Measure every answer with every source.
	sources := f.ill.Config.Rarity.Sources
	for _, src := range sources {
		if src.Hook() {
			continue
		}
		for _, it := range items {
			if it.ok {
				it.titles[src.Key()] = f.titleOn(src.Project, it.page, it.links)
			}
		}
		switch src.Kind {
		case "pageviews":
			if err := f.fetchViews(ctx, src, items); err != nil {
				return aq, warns, err
			}
		case "clickstream":
			if len(ctxPages) == 0 {
				continue
			}
			var ctxTitles []string
			for _, p := range ctxPages {
				if t := f.titleOn(src.Project, p, links[p.WikidataID]); t != "" {
					ctxTitles = append(ctxTitles, t)
				}
			}
			clicks, err := f.clickstream(ctx, src.Project, ctxTitles)
			if err != nil {
				return aq, warns, err
			}
			for _, it := range items {
				if t := it.titles[src.Key()]; t != "" {
					for _, ct := range ctxTitles {
						it.values[src.Key()] += float64(clicks[ct][t])
					}
				}
			}
		}
	}

	// 4b. User-written sources see what Wikimedia measured and add their own.
	var hookResps []HookResponse
	for _, src := range sources {
		if !src.Hook() {
			continue
		}
		resp, err := callHook(ctx, src, f.ill.Dir, f.hookRequest(q, items))
		if err != nil {
			warns = append(warns, fmt.Sprintf("%s: %s failed: %v", q.ID, src.Key(), err))
			continue
		}
		hookResps = append(hookResps, resp)
		for _, it := range items {
			if v, ok := resp.Values[it.answer.ID]; ok && v > 0 {
				it.values[src.Key()] = v
				it.hooked = true
			}
		}
	}

	// 5. Each source's values (dampened by the curve) become shares; shares
	// are averaged by weight.
	curve := f.ill.Config.Rarity.Curve
	weightSum := 0.0
	for _, src := range sources {
		total := 0.0
		for _, it := range items {
			if it.has() {
				total += math.Pow(it.values[src.Key()], curve)
			}
		}
		if total == 0 {
			if src.Kind == "clickstream" && len(ctxPages) == 0 {
				continue // validate already warns about the missing <context>
			}
			warns = append(warns, fmt.Sprintf("%s: %s had no data for any answer", q.ID, src.Key()))
			continue
		}
		weightSum += src.Weight
		for _, it := range items {
			if it.has() {
				it.share += src.Weight * math.Pow(it.values[src.Key()], curve) / total
			}
		}
	}
	var measured []*scored
	for _, it := range items {
		if !it.has() {
			continue
		}
		if weightSum > 0 {
			it.share /= weightSum
		}
		measured = append(measured, it)
	}

	// 6. Rarity percentiles -> tiers.
	shares := make([]float64, len(measured))
	for i, it := range measured {
		shares[i] = it.share
	}
	rarities := game.Rarity(shares)
	rarest := f.tiers.ForRarity(100).ID
	for i, it := range measured {
		a := it.answer
		if a.Locked {
			continue
		}
		a.Share, a.Rarity = it.share, rarities[i]
		a.Signals = &content.Signals{Sitelinks: it.links.Count}
		for _, src := range sources {
			a.Signals.Items = append(a.Signals.Items, content.Signal{
				Kind: src.Kind, Project: src.Project, Title: it.titles[src.Key()], Value: it.values[src.Key()],
			})
		}
		if it.auto {
			a.Tier = f.tiers.ForRarity(a.Rarity).ID
		}
	}
	for _, it := range items {
		if !it.has() && it.auto {
			it.answer.Tier, it.answer.Share, it.answer.Rarity = rarest, 0, 0
		}
	}
	f.promoteElite(items)

	// User-written sources may force tiers and supply notes; humans still win.
	for _, resp := range hookResps {
		for _, it := range items {
			a := it.answer
			if t, ok := resp.Tiers[a.ID]; ok && it.auto {
				if _, valid := f.ill.Config.TierByID(t); valid {
					a.Tier = t
				} else {
					warns = append(warns, fmt.Sprintf("%s: a rarity hook set %s to unknown tier %q", q.ID, a.ID, t))
				}
			}
			if n, ok := resp.Notes[a.ID]; ok && a.Note == "" && !a.Locked {
				a.Note = strings.TrimSpace(n)
			}
		}
	}

	// 7. Redirects become aliases (for drafts only), unless they'd collide
	// with another answer.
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
		if it.ok && it.auto { // a reviewed answer's aliases are the human's call
			it.answer.Aliases = addRedirectAliases(it.answer, it.page.Redirects, taken)
		}
	}

	// Most common first: easiest to review top-down.
	sort.SliceStable(items, func(i, j int) bool { return items[i].answer.Share > items[j].answer.Share })
	for _, it := range items {
		aq.Answers = append(aq.Answers, *it.answer)
	}
	return aq, warns, nil
}

// titleOn finds an article's title on another project via Wikidata. On the
// primary project it's the resolved title; projects Wikidata doesn't link
// (e.g. Wiktionary) use the same title.
func (f *filler) titleOn(project string, page wiki.Page, links wiki.Sitelinks) string {
	if project == f.primary {
		return page.Title
	}
	if t, ok := links.Titles[wiki.SiteID(project)]; ok {
		return t
	}
	if strings.HasSuffix(project, ".wiktionary") {
		return page.Title
	}
	return ""
}

func (f *filler) fetchViews(ctx context.Context, src content.RaritySource, items []*scored) error {
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var firstErr error
	for _, it := range items {
		title := it.titles[src.Key()]
		if !it.ok || title == "" {
			continue
		}
		wg.Add(1)
		go func(it *scored, title string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			v, err := f.wiki.MedianMonthlyViews(ctx, src.Project, title, f.ill.Config.Rarity.Months, f.opts.Now)
			mu.Lock()
			defer mu.Unlock()
			if err != nil && firstErr == nil {
				firstErr = err
			}
			it.values[src.Key()] = float64(v)
		}(it, title)
	}
	wg.Wait()
	return firstErr
}

// clickstream returns clicks from context articles, using what the run
// already fetched where possible.
func (f *filler) clickstream(ctx context.Context, project string, contexts []string) (map[string]map[string]int64, error) {
	memo := f.clicks[project]
	if memo == nil {
		memo = map[string]map[string]int64{}
		f.clicks[project] = memo
	}
	var missing []string
	for _, c := range contexts {
		if _, ok := memo[c]; !ok {
			missing = append(missing, c)
		}
	}
	if len(missing) > 0 {
		got, err := f.wiki.Clickstream(ctx, project, missing, f.opts.Now)
		if err != nil {
			return nil, err
		}
		for _, c := range missing {
			memo[c] = got[c]
		}
	}
	return memo, nil
}

// prefetchClickstream fetches every context the run needs in one pass per
// project, so a multi-day run streams each dump at most once.
func (f *filler) prefetchClickstream(ctx context.Context, targets []*target) error {
	var projects []string
	for _, s := range f.ill.Config.Rarity.Sources {
		if s.Kind == "clickstream" {
			projects = append(projects, s.Project)
		}
	}
	if len(projects) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var contexts []string
	for _, t := range targets {
		for _, q := range f.pending(t) {
			for _, c := range q.Contexts {
				if !seen[c] {
					seen[c] = true
					contexts = append(contexts, c)
				}
			}
		}
	}
	if len(contexts) == 0 {
		return nil
	}
	pages, err := f.wiki.Resolve(ctx, f.primary, contexts)
	if err != nil {
		return err
	}
	var qids []string
	for _, p := range pages {
		if p.WikidataID != "" {
			qids = append(qids, p.WikidataID)
		}
	}
	links, err := f.wiki.Sitelinks(ctx, qids)
	if err != nil {
		return err
	}
	for _, project := range projects {
		var titles []string
		for _, c := range contexts {
			p := pages[c]
			if p.Missing {
				continue
			}
			if t := f.titleOn(project, p, links[p.WikidataID]); t != "" {
				titles = append(titles, t)
			}
		}
		if _, err := f.clickstream(ctx, project, titles); err != nil {
			return err
		}
	}
	return nil
}

// promoteElite suggests elite answers: obscure (rarity at or above the elite
// tier's minRarity) yet covered by many language editions of Wikipedia -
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
			all = append(all, it.links.Count)
		}
		if it.answer.Tier == elite.ID && !it.auto {
			count++ // a human already chose this one
		}
		if it.auto && it.ok && it.answer.Rarity >= elite.MinRarity {
			pool = append(pool, it)
		}
	}
	median := medianInt(all)
	sort.SliceStable(pool, func(i, j int) bool {
		if pool[i].links.Count != pool[j].links.Count {
			return pool[i].links.Count > pool[j].links.Count
		}
		return pool[i].answer.Rarity > pool[j].answer.Rarity
	})
	for _, it := range pool {
		if count >= rule.Max {
			break
		}
		if it.links.Count >= rule.MinSitelinks && it.links.Count >= median {
			it.answer.Tier = elite.ID
			count++
		}
	}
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

// hookRequest describes a question and its candidates for user-written
// rarity sources.
func (f *filler) hookRequest(q content.Question, items []*scored) HookRequest {
	req := HookRequest{
		Illion:   f.ill.Config.Name,
		Date:     f.label,
		Question: HookQuestion{ID: q.ID, Prompt: q.Prompt, Hint: q.Hint, Contexts: q.Contexts},
	}
	common := f.tiers.Common().ID
	ordered := []string{common}
	for _, t := range f.ill.Config.Tiers {
		if t.ID != common {
			ordered = append(ordered, t.ID)
		}
	}
	req.Tiers = ordered
	for _, it := range items {
		ha := HookAnswer{ID: it.answer.ID, Name: it.answer.Name, Aliases: it.answer.Aliases, Wiki: it.answer.Wiki, Signals: map[string]int64{}}
		for k, v := range it.values {
			ha.Signals[k] = int64(math.Round(v))
		}
		req.Answers = append(req.Answers, ha)
	}
	return req
}
