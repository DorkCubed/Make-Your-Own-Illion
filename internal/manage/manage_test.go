package manage

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/content"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/wiki"
)

// fakeWiki knows every title and gives each a view count from its length.
type fakeWiki struct{}

func (fakeWiki) Resolve(_ context.Context, _ string, titles []string) (map[string]wiki.Page, error) {
	out := map[string]wiki.Page{}
	for _, t := range titles {
		out[t] = wiki.Page{Title: t, WikidataID: "Q" + t}
	}
	return out, nil
}
func (fakeWiki) MedianMonthlyViews(_ context.Context, _, title string, _ int, _ time.Time) (int64, error) {
	return int64(len(title) * 1000), nil
}
func (fakeWiki) Sitelinks(context.Context, []string) (map[string]wiki.Sitelinks, error) {
	return map[string]wiki.Sitelinks{}, nil
}
func (fakeWiki) CategoryMembers(context.Context, string, string) ([]string, error) { return nil, nil }
func (fakeWiki) Clickstream(context.Context, string, []string, time.Time) (map[string]map[string]int64, error) {
	return map[string]map[string]int64{}, nil
}

func setup(t *testing.T) string {
	dir := t.TempDir()
	write := func(name, body string) {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755)
		os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644)
	}
	write("illion.xml", `<illion name="Testillion" timezone="UTC"><schedule questions="2"/></illion>`)
	write("questions.xml", "<questions>\n  <day date=\"2030-01-01\">\n    <question id=\"old\"><prompt>Old</prompt></question>\n  </day>\n</questions>\n")
	write("answers/2030-01-01.xml", `<answers date="2030-01-01"><question id="old"><answer id="x" tier="common" reviewed="true"><name>X</name></answer></question></answers>`)
	return dir
}

func q(prompt string, names ...string) content.Question {
	out := content.Question{Prompt: prompt}
	for _, n := range names {
		out.Candidates = append(out.Candidates, content.Candidate{Name: n})
	}
	return out
}

func TestAddQuestionsIsHandsOff(t *testing.T) {
	dir := setup(t)
	o := Options{Wiki: fakeWiki{}, Now: time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)}

	// Three new questions, two a day: today gets the first two straight away,
	// tomorrow the third (a short day, so nothing is stranded).
	added, rep, err := AddQuestions(context.Background(), dir, []content.Question{
		q("First one", "Apple", "Banana", "Cherry"),
		q("Second one", "Dog", "Elephant"),
		q("Third one", "Fig", "Grape"),
	}, o)
	if err != nil {
		t.Fatal(err)
	}
	if len(added) != 3 || added[0].ID != "first-one" {
		t.Fatalf("added = %+v", added)
	}
	if len(rep.Scheduled) != 2 || rep.Scheduled[0].Date != "2030-01-02" || len(rep.Scheduled[0].Questions) != 2 ||
		rep.Scheduled[1].Date != "2030-01-03" || rep.Scheduled[1].Questions[0] != "third-one" {
		t.Fatalf("scheduled = %+v", rep.Scheduled)
	}

	ill, err := content.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, date := range []string{"2030-01-02", "2030-01-03"} {
		if !ill.Playable(date) {
			t.Errorf("%s isn't playable", date)
		}
	}
	if aq := ill.Answers["2030-01-02"].Question("first-one"); aq == nil || len(aq.Answers) != 3 {
		t.Fatalf("first-one answers = %+v", aq)
	}
	if len(ill.Questions.Pool) != 0 || (ill.PoolAnswers != nil && len(ill.PoolAnswers.Questions) != 0) {
		t.Errorf("pool should be empty: %d questions, answers %+v", len(ill.Questions.Pool), ill.PoolAnswers)
	}
	if issues := ill.Validate("2030-01-02"); content.HasErrors(issues) {
		t.Errorf("not valid: %v", issues)
	}

	// Two more: nothing is due (today and tomorrow are taken), so they wait
	// in the pool - already answered.
	_, rep, err = AddQuestions(context.Background(), dir, []content.Question{q("Fourth", "Hat"), q("Fifth", "Ink")}, o)
	if err != nil || len(rep.Scheduled) != 0 {
		t.Fatalf("second add: %v %+v", err, rep)
	}
	ill, _ = content.Load(dir)
	if len(ill.Questions.Pool) != 2 || ill.PoolAnswers.Question("fourth") == nil {
		t.Fatalf("waiting questions should be answered in the pool")
	}

	// The next day, upkeep schedules the oldest waiting question first.
	o.Now = o.Now.AddDate(0, 0, 2)
	rep, err = Maintain(context.Background(), dir, o)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Scheduled) == 0 || rep.Scheduled[0].Questions[0] != "fourth" {
		t.Fatalf("upkeep = %+v", rep)
	}
}

func TestParseCandidates(t *testing.T) {
	got := ParseCandidates("Up | Up (2009 film) | Carl, Russell\n\nCars; Toy Story|")
	if len(got) != 3 || got[0].Wiki != "Up (2009 film)" || got[0].Aliases != "Carl|Russell" || got[2].Name != "Toy Story" {
		t.Fatalf("got %+v", got)
	}
}
