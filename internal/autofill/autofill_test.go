package autofill

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/content"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/wiki"
)

type fakeWiki struct {
	views     map[string]int64
	sitelinks map[string]int
	redirects map[string][]string
}

func (f *fakeWiki) Resolve(_ context.Context, titles []string) (map[string]wiki.Page, error) {
	out := map[string]wiki.Page{}
	for _, t := range titles {
		if _, ok := f.views[t]; !ok {
			out[t] = wiki.Page{Title: t, Missing: true}
			continue
		}
		out[t] = wiki.Page{Title: t, WikidataID: "Q-" + t, Redirects: f.redirects[t]}
	}
	return out, nil
}

func (f *fakeWiki) MedianMonthlyViews(_ context.Context, title string, _ int, _ time.Time) (int64, error) {
	return f.views[title], nil
}

func (f *fakeWiki) Sitelinks(_ context.Context, ids []string) (map[string]int, error) {
	out := map[string]int{}
	for _, id := range ids {
		out[id] = f.sitelinks[id[2:]]
	}
	return out, nil
}

func (f *fakeWiki) CategoryMembers(context.Context, string) ([]string, error) { return nil, nil }

func writeIllion(t *testing.T, answers string) *content.Illion {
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
	must("illion.xml", `<illion name="Testillion"/>`)
	must("questions.xml", `<questions><day date="2030-01-01"><question id="q">
		<prompt>Name a thing</prompt>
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
		views:     map[string]int64{"Big": 9000, "Medium": 700, "Small": 150, "Notable": 60, "Tiny": 30},
		sitelinks: map[string]int{"Big": 120, "Medium": 60, "Small": 10, "Notable": 90, "Tiny": 5},
		redirects: map[string][]string{"Big": {"The Big One", "Big (thing)", "Big Wrong", "List of Big"}},
	}
}

func TestRunDraftsTiers(t *testing.T) {
	ill := writeIllion(t, "")
	res, err := Run(context.Background(), ill, fake(), Options{Dates: []string{"2030-01-01"}})
	if err != nil {
		t.Fatal(err)
	}
	if !res[0].Written || len(res[0].Warnings) != 1 { // Ghost has no article
		t.Fatalf("result = %+v", res[0])
	}
	reloaded, err := content.Load(ill.Dir)
	if err != nil {
		t.Fatal(err)
	}
	q := reloaded.Answers["2030-01-01"].Question("q")
	tiers := map[string]string{}
	for _, a := range q.Answers {
		tiers[a.ID] = a.Tier
		if a.Reviewed {
			t.Errorf("%s: drafts must start unreviewed", a.ID)
		}
	}
	want := map[string]string{"big": "common", "medium": "common", "small": "rare", "notable": "elite", "tiny": "deep", "ghost": "deep"}
	for id, tier := range want {
		if tiers[id] != tier {
			t.Errorf("%s: tier %s, want %s (all: %v)", id, tiers[id], tier, tiers)
		}
	}
	if q.Answers[0].ID != "big" || len(q.Answers[0].Aliases) != 2 { // "Big (thing)" and "List of Big" are noise
		t.Errorf("big aliases = %v", q.Answers[0].Aliases)
	}
}

func TestRunRespectsHumans(t *testing.T) {
	ill := writeIllion(t, `<answers date="2030-01-01"><question id="q">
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
	reloaded, _ := content.Load(ill.Dir)
	q := reloaded.Answers["2030-01-01"].Question("q")
	got := map[string]content.Answer{}
	for _, a := range q.Answers {
		got[a.ID] = a
	}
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
