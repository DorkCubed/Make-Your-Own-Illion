// Package match turns what a player typed into one of the question's answers.
//
// The order of checks is what makes autocorrect safe:
//
//  1. exact  - the input is an answer's name or alias (ignoring case, accents,
//     punctuation, a leading "the" and spaces). A valid answer typed exactly
//     always wins, so "Austria" never turns into "Australia".
//  2. partial - every word typed is a whole word of exactly one answer
//     ("messi" -> "Lionel Messi"). If several answers fit, the player is
//     asked which one they meant instead of us guessing.
//  3. fuzzy  - typos, allowing more edits for longer names.
package match

import (
	"strings"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/textnorm"
)

// Entry is something a player might be trying to type.
type Entry struct {
	ID      string
	Name    string
	Aliases []string
	Wrong   bool   // a known wrong answer
	Reason  string // why it's wrong
}

// Kind is the outcome of a match.
type Kind int

const (
	NoMatch   Kind = iota // not a known answer
	Match                 // a valid answer
	Wrong                 // a known wrong answer
	Ambiguous             // close to several valid answers
)

func (k Kind) String() string {
	return [...]string{"nomatch", "match", "wrong", "ambiguous"}[k]
}

// Result is what Match decided.
type Result struct {
	Kind       Kind
	Entry      *Entry   // for Match and Wrong
	Corrected  bool     // the input was turned into a different, better spelling
	Via        string   // "exact", "partial" or "fuzzy"
	Candidates []*Entry // for Ambiguous
}

type key struct {
	entry   int
	full    string   // "lionel messi"
	compact string   // "lionelmessi"
	tokens  []string // ["lionel", "messi"]
}

// Matcher matches inputs against a fixed set of entries.
type Matcher struct {
	entries []Entry
	keys    []key
	exact   map[string][]int // full or compact key -> entry indexes
}

// New builds a matcher.
func New(entries []Entry) *Matcher {
	m := &Matcher{entries: entries, exact: map[string][]int{}}
	for i, e := range entries {
		for _, s := range append([]string{e.Name}, e.Aliases...) {
			full := textnorm.Key(s)
			if full == "" {
				continue
			}
			k := key{entry: i, full: full, compact: textnorm.Compact(full), tokens: strings.Fields(full)}
			m.keys = append(m.keys, k)
			m.exact[k.full] = appendUnique(m.exact[k.full], i)
			m.exact[k.compact] = appendUnique(m.exact[k.compact], i)
		}
	}
	return m
}

// Match resolves one input.
func (m *Matcher) Match(input string) Result {
	in := textnorm.Key(input)
	if in == "" {
		return Result{Kind: NoMatch}
	}
	if hit := m.exact[in]; len(hit) > 0 {
		return m.decide(hit, in, "exact")
	}
	if hit := m.exact[textnorm.Compact(in)]; len(hit) > 0 {
		return m.decide(hit, in, "exact")
	}
	if hit := m.partial(in); len(hit) > 0 {
		return m.decide(hit, in, "partial")
	}
	if hit := m.fuzzy(in); len(hit) > 0 {
		return m.decide(hit, in, "fuzzy")
	}
	return Result{Kind: NoMatch}
}

// decide turns a set of equally good entries into a result. Valid answers are
// preferred over wrong ones; several valid answers means we ask.
func (m *Matcher) decide(hit []int, in, via string) Result {
	var valid, wrong []int
	for _, i := range hit {
		if m.entries[i].Wrong {
			wrong = append(wrong, i)
		} else {
			valid = append(valid, i)
		}
	}
	switch {
	case len(valid) == 1:
		e := &m.entries[valid[0]]
		return Result{Kind: Match, Entry: e, Via: via, Corrected: in != textnorm.Key(e.Name)}
	case len(valid) > 1:
		r := Result{Kind: Ambiguous, Via: via}
		for _, i := range valid {
			r.Candidates = append(r.Candidates, &m.entries[i])
		}
		return r
	default:
		e := &m.entries[wrong[0]]
		return Result{Kind: Wrong, Entry: e, Via: via, Corrected: in != textnorm.Key(e.Name)}
	}
}

// Words that say nothing on their own ("fc" matches half of football).
var stopwords = map[string]bool{
	"fc": true, "cf": true, "sc": true, "ac": true, "afc": true, "cd": true, "club": true,
	"de": true, "da": true, "do": true, "dos": true, "das": true, "del": true, "la": true,
	"le": true, "of": true, "and": true, "the": true, "van": true, "von": true, "der": true,
}

// partial finds entries where every meaningful typed word is a whole word of
// one of the entry's names.
func (m *Matcher) partial(in string) []int {
	var words []string
	for _, w := range strings.Fields(in) {
		if !stopwords[w] {
			words = append(words, w)
		}
	}
	if len(words) == 0 || len(strings.Join(words, "")) < 3 {
		return nil
	}
	var hit []int
	for _, k := range m.keys {
		if len(k.tokens) < len(words) {
			continue
		}
		if containsAll(k.tokens, words) {
			hit = appendUnique(hit, k.entry)
		}
	}
	return hit
}

// fuzzy finds the entries with the smallest edit distance within tolerance.
// Single-word inputs are also compared word-by-word, so "mesi" finds "messi"
// inside "lionel messi".
func (m *Matcher) fuzzy(in string) []int {
	if len([]rune(in)) < 4 {
		return nil
	}
	single := !strings.Contains(in, " ")
	best := -1
	var hit []int
	consider := func(entry int, a, b string) {
		limit := tolerance(b)
		if limit == 0 {
			return
		}
		d := distance(a, b, limit)
		if d > limit {
			return
		}
		switch {
		case best == -1 || d < best:
			best, hit = d, []int{entry}
		case d == best:
			hit = appendUnique(hit, entry)
		}
	}
	for _, k := range m.keys {
		consider(k.entry, in, k.full)
		consider(k.entry, textnorm.Compact(in), k.compact)
		if single && len(k.tokens) > 1 {
			for i, t := range k.tokens {
				if !stopwords[t] {
					consider(k.entry, in, t)
				}
				if i+1 < len(k.tokens) { // "vanbasten" vs "van basten"
					consider(k.entry, in, t+k.tokens[i+1])
				}
			}
		}
	}
	return hit
}

// tolerance is how many typos a key of this length forgives.
func tolerance(s string) int {
	switch n := len([]rune(s)); {
	case n <= 4:
		return 0
	case n <= 7:
		return 1
	case n <= 11:
		return 2
	default:
		return 3
	}
}

// distance is the optimal-string-alignment (Damerau-Levenshtein) distance,
// giving up early once it exceeds limit.
func distance(a, b string, limit int) int {
	ra, rb := []rune(a), []rune(b)
	if abs(len(ra)-len(rb)) > limit {
		return limit + 1
	}
	prev2 := make([]int, len(rb)+1)
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		rowMin := cur[0]
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
			if i > 1 && j > 1 && ra[i-1] == rb[j-2] && ra[i-2] == rb[j-1] {
				cur[j] = min(cur[j], prev2[j-2]+1)
			}
			rowMin = min(rowMin, cur[j])
		}
		if rowMin > limit {
			return limit + 1
		}
		prev2, prev, cur = prev, cur, prev2
	}
	return prev[len(rb)]
}

func containsAll(haystack, needles []string) bool {
	for _, n := range needles {
		found := false
		for _, h := range haystack {
			if h == n {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func appendUnique(s []int, v int) []int {
	for _, x := range s {
		if x == v {
			return s
		}
	}
	return append(s, v)
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
