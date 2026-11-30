package match

import "testing"

func testMatcher() *Matcher {
	return New([]Entry{
		{ID: "lionel-messi", Name: "Lionel Messi", Aliases: []string{"Leo Messi"}},
		{ID: "cristiano-ronaldo", Name: "Cristiano Ronaldo", Aliases: []string{"CR7"}},
		{ID: "ronaldo-nazario", Name: "Ronaldo Nazário", Aliases: []string{"R9"}},
		{ID: "ronaldinho", Name: "Ronaldinho", Aliases: []string{"Ronaldinho Gaúcho"}},
		{ID: "kaka", Name: "Kaká"},
		{ID: "marco-van-basten", Name: "Marco van Basten"},
		{ID: "austria", Name: "Austria"},
		{ID: "australia", Name: "Australia"},
		{ID: "neymar", Name: "Neymar", Wrong: true, Reason: "Never won it"},
		{ID: "andres-iniesta", Name: "Andrés Iniesta", Wrong: true, Reason: "Runner-up in 2010"},
	})
}

func TestMatch(t *testing.T) {
	m := testMatcher()
	cases := []struct {
		in        string
		kind      Kind
		id        string
		corrected bool
	}{
		{"Lionel Messi", Match, "lionel-messi", false},
		{"  lionel   MESSI!! ", Match, "lionel-messi", false},
		{"messi", Match, "lionel-messi", true},          // partial
		{"Messi Lionel", Match, "lionel-messi", true},   // word order
		{"mesi", Match, "lionel-messi", true},           // typo inside a word
		{"Lionel Mesii", Match, "lionel-messi", true},   // typo
		{"cr7", Match, "cristiano-ronaldo", true},       // alias
		{"kaka", Match, "kaka", false},                  // accents
		{"Ronaldino", Match, "ronaldinho", true},        // typo
		{"vanbasten", Match, "marco-van-basten", true},  // spacing
		{"Van Basten", Match, "marco-van-basten", true}, // partial
		{"Austria", Match, "austria", false},            // exact beats fuzzy
		{"Australia", Match, "australia", false},
		{"Neymar Jr", NoMatch, "", false}, // "jr" isn't part of any name
		{"neymar", Wrong, "neymar", false},
		{"Iniesta", Wrong, "andres-iniesta", true},
		{"Pele", NoMatch, "", false},
		{"", NoMatch, "", false},
		{"fc", NoMatch, "", false},
	}
	for _, c := range cases {
		r := m.Match(c.in)
		if r.Kind != c.kind {
			t.Errorf("%q: kind = %v, want %v", c.in, r.Kind, c.kind)
			continue
		}
		if c.id != "" && r.Entry.ID != c.id {
			t.Errorf("%q: matched %s, want %s", c.in, r.Entry.ID, c.id)
		}
		if c.id != "" && r.Corrected != c.corrected {
			t.Errorf("%q: corrected = %v, want %v", c.in, r.Corrected, c.corrected)
		}
	}
}

func TestAmbiguous(t *testing.T) {
	r := testMatcher().Match("Ronaldo")
	if r.Kind != Ambiguous {
		t.Fatalf("Ronaldo: kind = %v, want ambiguous", r.Kind)
	}
	got := map[string]bool{}
	for _, c := range r.Candidates {
		got[c.ID] = true
	}
	if !got["cristiano-ronaldo"] || !got["ronaldo-nazario"] || len(got) != 2 {
		t.Fatalf("Ronaldo: candidates = %v", got)
	}
}

func TestDistance(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"messi", "messi", 0},
		{"mesi", "messi", 1},
		{"emssi", "messi", 1}, // transposition
		{"rivaldo", "ronaldo", 2},
	}
	for _, c := range cases {
		if got := distance(c.a, c.b, 5); got != c.want {
			t.Errorf("distance(%q,%q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}
