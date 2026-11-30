package autofill

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/content"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/wiki"
)

type fakeWiki struct {
	views     map[string]map[string]int64 // project -> title -> views
	sitelinks map[string]int
	ptTitles  map[string]string // en title -> pt title
	redirects map[string][]string
	clicks    map[string]map[string]int64 // context -> title -> clicks
	streams   int
}

func (f *fakeWiki) Resolve(_ context.Context, project string, titles []string) (map[string]wiki.Page, error) {
	out := map[string]wiki.Page{}
	for _, t := range titles {
		_, isAnswer := f.views["en.wikipedia"][t]
		_, isContext := f.clicks[t]
		if !isAnswer && !isContext {
			out[t] = wiki.Page{Title: t, Missing: true}
			continue
		}
		out[t] = wiki.Page{Title: t, WikidataID: "Q-" + t, Redirects: f.redirects[t]}
	}
	return out, nil
}

func (f *fakeWiki) MedianMonthlyViews(_ context.Context, project, title string, _ int, _ time.Time) (int64, error) {
	return f.views[project][title], nil
}

func (f *fakeWiki) Sitelinks(_ context.Context, ids []string) (map[string]wiki.Sitelinks, error) {
	out := map[string]wiki.Sitelinks{}
	for _, id := range ids {
		en := id[2:]
		sl := wiki.Sitelinks{Count: f.sitelinks[en], Titles: map[string]string{"enwiki": en}}
		if pt, ok := f.ptTitles[en]; ok {
			sl.Titles["ptwiki"] = pt
		}
		out[id] = sl
	}
	return out, nil
}

func (f *fakeWiki) CategoryMembers(context.Context, string, string) ([]string, error) {
	return nil, nil
}

func (f *fakeWiki) Clickstream(_ context.Context, _ string, contexts []string, _ time.Time) (map[string]map[string]int64, error) {
	f.streams++
	out := map[string]map[string]int64{}
	for _, c := range contexts {
		out[c] = f.clicks[c]
	}
	return out, nil
}

func writeIllion(t *testing.T, config, answers string) *content.Illion {
	t.Helper()
	dir := t.TempDir()
	must := func(name, body string) {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if config == "" {
		config = `<illion name="Testillion"/>`
	}
	must("illion.xml", config)
	must("questions.xml", `<questions><day date="2030-01-01"><question id="q">
		<prompt>Name a thing</prompt>
		<context>Things</context>
		<candidates>
			<candidate>Big</candidate>
			<candidate>Medium</candidate>
			<candidate>Small</candidate>
			<candidate>Notable</candidate>
			<candidate>Tiny</candidate>
			<candidate wiki="Nope">Ghost</candidate>
		</candidates></question></day></questions>`)
	if answers != "" {
		must("answers/2030-01-01.xml", answers)
	}
	ill, err := content.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return ill
}

func fake() *fakeWiki {
	return &fakeWiki{
		views: map[string]map[string]int64{
			"en.wikipedia": {"Big": 9000, "Medium": 700, "Small": 150, "Notable": 60, "Tiny": 30},
			"pt.wikipedia": {"Grande": 10, "Pequeno": 9000},
		},
		sitelinks: map[string]int{"Big": 120, "Medium": 60, "Small": 10, "Notable": 90, "Tiny": 5},
		ptTitles:  map[string]string{"Big": "Grande", "Small": "Pequeno"},
		redirects: map[string][]string{"Big": {"The Big One", "Big (thing)", "Big Wrong", "List of Big"}},
		clicks:    map[string]map[string]int64{"Things": {"Tiny": 5000, "Big": 10}},
	}
}

func load(t *testing.T, dir string) *content.AnswerQuestion {
	t.Helper()
	ill, err := content.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return ill.Answers["2030-01-01"].Question("q")
}

func byID(q *content.AnswerQuestion) map[string]content.Answer {
	out := map[string]content.Answer{}
	for _, a := range q.Answers {
		out[a.ID] = a
	}
	return out
}

func TestRunDraftsTiers(t *testing.T) {
	ill := writeIllion(t, "", "")
	res, err := Run(context.Background(), ill, fake(), Options{Dates: []string{"2030-01-01"}})
	if err != nil {
		t.Fatal(err)
	}
	if !res[0].Written || len(res[0].Warnings) != 1 { // Ghost has no article
		t.Fatalf("result = %+v", res[0])
	}
	q := load(t, ill.Dir)
	got := byID(q)
	// sqrt-dampened shares 0.65 / 0.18 / 0.08 / 0.05 / 0.04 give rarities
	// 0 / 65 / 83 / 91 / 96; Notable is obscure but widely covered -> elite.
	want := map[string]string{"big": "common", "medium": "uncommon", "small": "rare", "notable": "elite", "tiny": "deep", "ghost": "deep"}
	for id, tier := range want {
		if got[id].Tier != tier {
			t.Errorf("%s: tier %s (rarity %.1f), want %s", id, got[id].Tier, got[id].Rarity, tier)
		}
		if got[id].Reviewed {
			t.Errorf("%s: drafts must start unreviewed", id)
		}
	}
	if got["medium"].Rarity < 60 || got["medium"].Rarity > 70 {
		t.Errorf("medium rarity = %v", got["medium"].Rarity)
	}
	if q.Answers[0].ID != "big" || len(q.Answers[0].Aliases) != 2 { // "Big (thing)" and "List of Big" are noise
		t.Errorf("big aliases = %v", q.Answers[0].Aliases)
	}
	if s := got["big"].Signals; s == nil || s.Sitelinks != 120 || len(s.Items) != 1 || s.Items[0].Value != 9000 {
		t.Errorf("big signals = %+v", s)
	}
}

func TestMultipleSources(t *testing.T) {
	// Portuguese Wikipedia (found through Wikidata) thinks Small is the big
	// one; clickstream from the context thinks Tiny is. Weighted together,
	// both should rise above where English pageviews alone put them.
	cfg := `<illion name="Testillion"><rarity curve="1">
		<source kind="pageviews" project="en.wikipedia" weight="1"/>
		<source kind="pageviews" project="pt.wikipedia" weight="1"/>
		<source kind="clickstream" project="en.wikipedia" weight="1"/>
	</rarity></illion>`
	ill := writeIllion(t, cfg, "")
	fw := fake()
	if _, err := Run(context.Background(), ill, fw, Options{Dates: []string{"2030-01-01"}}); err != nil {
		t.Fatal(err)
	}
	got := byID(load(t, ill.Dir))
	if got["small"].Share <= got["medium"].Share || got["tiny"].Share <= got["notable"].Share {
		t.Errorf("shares didn't combine: %+v", got)
	}
	items := got["small"].Signals.Items
	if len(items) != 3 || items[1].Project != "pt.wikipedia" || items[1].Title != "Pequeno" || items[1].Value != 9000 {
		t.Errorf("small signals = %+v", items)
	}
	if fw.streams != 1 {
		t.Errorf("clickstream fetched %d times, want once per run", fw.streams)
	}
}

func TestRunRespectsHumans(t *testing.T) {
	ill := writeIllion(t, "", `<answers date="2030-01-01"><question id="q">
		<answer id="big" tier="rare" reviewed="true"><name>Big</name></answer>
		<answer id="tiny" tier="common" locked="true"><name>Tiny</name><alias>Wee</alias></answer>
		<answer id="extra" tier="uncommon" reviewed="true"><name>Extra</name></answer>
		<answer id="stale" tier="common"><name>Stale</name></answer>
		<wrong reason="nope"><name>Big Wrong</name></wrong>
	</question></answers>`)

	// Without --refresh an existing question is left alone.
	res, _ := Run(context.Background(), ill, fake(), Options{Dates: []string{"2030-01-01"}})
	if res[0].Written {
		t.Fatal("rewrote a question that already had answers")
	}

	if _, err := Run(context.Background(), ill, fake(), Options{Dates: []string{"2030-01-01"}, Refresh: true}); err != nil {
		t.Fatal(err)
	}
	q := load(t, ill.Dir)
	got := byID(q)
	if got["big"].Tier != "rare" || got["big"].Signals == nil {
		t.Errorf("reviewed answer: tier %s signals %v - tier must stay, signals refresh", got["big"].Tier, got["big"].Signals)
	}
	if got["tiny"].Tier != "common" || got["tiny"].Signals != nil || len(got["tiny"].Aliases) != 1 {
		t.Errorf("locked answer changed: %+v", got["tiny"])
	}
	if _, ok := got["extra"]; !ok {
		t.Error("hand-added reviewed answer was dropped")
	}
	if _, ok := got["stale"]; ok {
		t.Error("stale unreviewed draft was kept")
	}
	for _, al := range got["big"].Aliases {
		if al == "Big Wrong" {
			t.Error("alias that collides with a wrong answer was added")
		}
	}
	if len(q.Wrong) != 1 {
		t.Error("wrong answers were lost")
	}
}

func TestRarityHooks(t *testing.T) {
	// A Go hook that only cares about "Tiny": huge popularity, a note and a
	// forced tier for "Small".
	var seen HookRequest
	RegisterHook("test-hook", func(_ context.Context, req HookRequest) (HookResponse, error) {
		seen = req
		return HookResponse{
			Values: map[string]float64{"tiny": 1e9},
			Tiers:  map[string]string{"small": "elite", "big": "deep"},
			Notes:  map[string]string{"small": "Hook note"},
		}, nil
	})
	// An HTTP hook that scores Ghost, which has no Wikipedia article at all.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer s3cret" {
			http.Error(w, "no token", http.StatusUnauthorized)
			return
		}
		w.Write([]byte(`{"values":{"ghost":0.5}}`))
	}))
	defer srv.Close()
	t.Setenv("TEST_HOOK_TOKEN", "s3cret")
	echo := `echo {"values":{"medium":0.25}}`
	if runtime.GOOS != "windows" {
		echo = `echo '{"values":{"medium":0.25}}'`
	}
	cfg := `<illion name="Testillion"><rarity curve="1">
		<source kind="pageviews" project="en.wikipedia" weight="1"/>
		<source kind="go" name="test-hook" weight="1"/>
		<source kind="http" name="web" url="` + srv.URL + `" tokenEnv="TEST_HOOK_TOKEN" weight="1"/>
		<source kind="command" name="cmd" command="` + strings.ReplaceAll(echo, `"`, "&quot;") + `" weight="1"/>
	</rarity></illion>`
	ill := writeIllion(t, cfg, `<answers date="2030-01-01"><question id="q">
		<answer id="big" tier="common" reviewed="true"><name>Big</name></answer>
	</question></answers>`)
	res, err := Run(context.Background(), ill, fake(), Options{Dates: []string{"2030-01-01"}, Refresh: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range res[0].Warnings {
		if strings.Contains(w, "failed") {
			t.Errorf("hook failed: %s", w)
		}
	}
	if seen.Question.Prompt != "Name a thing" || len(seen.Answers) != 6 || seen.Answers[0].Signals["pageviews:en.wikipedia"] == 0 || seen.Tiers[0] != "common" {
		t.Errorf("hook request = %+v", seen)
	}
	got := byID(load(t, ill.Dir))
	if got["tiny"].Tier != "common" {
		t.Errorf("hook value should make tiny the most popular: %s (rarity %v)", got["tiny"].Tier, got["tiny"].Rarity)
	}
	if got["small"].Tier != "elite" || got["small"].Note != "Hook note" {
		t.Errorf("forced tier/note: %+v", got["small"])
	}
	if got["big"].Tier != "common" {
		t.Errorf("hooks must not re-tier reviewed answers: %s", got["big"].Tier)
	}
	if got["ghost"].Share == 0 || got["medium"].Signals == nil || len(got["medium"].Signals.Items) != 4 {
		t.Errorf("http/command hooks: ghost %+v medium %+v", got["ghost"], got["medium"].Signals)
	}
}
