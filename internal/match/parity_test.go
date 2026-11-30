package match_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/content"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/match"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/textnorm"
)

// The static export runs a JavaScript port of this matcher in the browser
// (internal/server/web/static/local.js). testdata/vectors.json pins down what
// the Go matcher does on hundreds of realistic inputs; this test checks Go
// against it and internal/server/jstest checks the JavaScript port. After an
// intentional matcher change: go test ./internal/match -run Parity -update
var update = flag.Bool("update", false, "rewrite testdata/vectors.json")

const vectorsPath = "testdata/vectors.json"

type vEntry struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Aliases []string `json:"aliases,omitempty"`
	Wrong   bool     `json:"wrong,omitempty"`
}

type vCase struct {
	Input      string   `json:"input"`
	Kind       string   `json:"kind"`
	ID         string   `json:"id,omitempty"`
	Corrected  bool     `json:"corrected,omitempty"`
	Candidates []string `json:"candidates,omitempty"`
}

type vSet struct {
	Name    string   `json:"name"`
	Entries []vEntry `json:"entries"`
	Cases   []vCase  `json:"cases"`
}

// Inputs everyone should agree on, whatever the question.
var extras = []string{"", "the", "  ", "fc", "zzzz", "Ronaldo", "ronaldinho gaucho", "Neymar Jr", "Atlantis",
	"Austria", "north korea", "messi", "Lionel Mesii", "van basten", "BRASIL", "são paulo", "sao paolo",
	"Fluminese", "Atletico", "Inter", "Galo", "Juninho", "Kleberson", "Zagalo", "felipao", "Czech",
	"west germany", "1958", "Ronaldo Nazario", "luis suarez", "Gerd Mueller", "Matthaeus", "L. Messi"}

func variants(s string) []string {
	r := []rune(s)
	out := []string{s, strings.ToUpper(s), textnorm.Fold(s)}
	if len(r) > 4 {
		m := len(r) / 2
		out = append(out, string(append(append([]rune{}, r[:m]...), r[m+1:]...))) // drop a letter
		sw := append([]rune{}, r...)
		sw[m-1], sw[m] = sw[m], sw[m-1] // swap two letters
		out = append(out, string(sw))
		out = append(out, string(r[:m])+string(r[m])+string(r[m:])) // double a letter
	}
	if w := strings.Fields(s); len(w) > 1 {
		out = append(out, w[len(w)-1], w[0])
	}
	return out
}

func buildSets(t *testing.T) []vSet {
	ill, err := content.Load("../../illions/brazillion")
	if err != nil {
		t.Fatal(err)
	}
	var dates []string
	for d := range ill.Answers {
		dates = append(dates, d)
	}
	sort.Strings(dates)
	var sets []vSet
	for _, date := range dates {
		for _, q := range ill.Answers[date].Questions {
			set := vSet{Name: date + "/" + q.ID}
			var entries []match.Entry
			inputs := map[string]bool{}
			for _, a := range q.Answers {
				set.Entries = append(set.Entries, vEntry{ID: a.ID, Name: a.Name, Aliases: a.Aliases})
				entries = append(entries, match.Entry{ID: a.ID, Name: a.Name, Aliases: a.Aliases})
				for _, v := range variants(a.Name) {
					inputs[v] = true
				}
				for _, al := range a.Aliases {
					inputs[al] = true
				}
			}
			for _, w := range q.Wrong {
				id := "wrong:" + content.Slugify(w.Name)
				set.Entries = append(set.Entries, vEntry{ID: id, Name: w.Name, Aliases: w.Aliases, Wrong: true})
				entries = append(entries, match.Entry{ID: id, Name: w.Name, Aliases: w.Aliases, Wrong: true})
				for _, v := range variants(w.Name) {
					inputs[v] = true
				}
			}
			for _, e := range extras {
				inputs[e] = true
			}
			var sorted []string
			for in := range inputs {
				sorted = append(sorted, in)
			}
			sort.Strings(sorted)
			m := match.New(entries)
			for _, in := range sorted {
				r := m.Match(in)
				c := vCase{Input: in, Kind: r.Kind.String(), Corrected: r.Corrected}
				if r.Entry != nil {
					c.ID = r.Entry.ID
				}
				for _, cand := range r.Candidates {
					c.Candidates = append(c.Candidates, cand.ID)
				}
				set.Cases = append(set.Cases, c)
			}
			sets = append(sets, set)
		}
	}
	return sets
}

func TestParityVectors(t *testing.T) {
	sets := buildSets(t)
	got, err := json.MarshalIndent(sets, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	if *update {
		if err := os.WriteFile(vectorsPath, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(vectorsPath)
	if err != nil {
		t.Fatalf("%v - run: go test ./internal/match -run Parity -update", err)
	}
	if !bytes.Equal(bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n")), got) {
		t.Fatal("the matcher's behaviour changed. If intended, run: go test ./internal/match -run Parity -update " +
			"(and make sure internal/server/web/static/local.js still agrees: node --test internal/server/jstest/local.test.mjs)")
	}
}
