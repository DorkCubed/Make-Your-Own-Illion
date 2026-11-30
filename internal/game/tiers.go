// Package game holds the rules: which tier an answer is in, how player data
// moves it, and how a day's questions are matched.
package game

import (
	"math"
	"sort"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/content"
)

// Rarity turns shares (how many players give each answer) into normalised
// percentages: for each answer, the % of players who'd give a strictly more
// popular answer. The most popular answer is 0; an answer nobody gives is
// close to 100. Because it's relative to the question, it works the same
// for a question with 4 answers and one with 400.
//
// Shares don't need to sum to 1 - they're normalised here.
func Rarity(shares []float64) []float64 {
	total := 0.0
	for _, s := range shares {
		total += max(s, 0)
	}
	out := make([]float64, len(shares))
	if total <= 0 {
		for i := range out {
			out[i] = 100
		}
		return out
	}
	idx := make([]int, len(shares))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool { return shares[idx[a]] > shares[idx[b]] })
	above := 0.0 // share held by strictly more popular answers
	for i := 0; i < len(idx); {
		j := i
		group := 0.0
		for j < len(idx) && shares[idx[j]] == shares[idx[i]] { // ties share a rarity
			group += max(shares[idx[j]], 0)
			j++
		}
		r := math.Round(1000*above/total) / 10
		for k := i; k < j; k++ {
			out[idx[k]] = r
		}
		above += group
		i = j
	}
	return out
}

// Tiers answers "which tier is this rarity in?" for one game.
type Tiers struct {
	normal []content.Tier // non-elite, rarest first (highest MinRarity first)
	elite  *content.Tier
	byID   map[string]content.Tier
}

// NewTiers indexes a config's tiers.
func NewTiers(cfg *content.Config) *Tiers {
	t := &Tiers{byID: map[string]content.Tier{}}
	for _, tier := range cfg.Tiers {
		t.byID[tier.ID] = tier
		if tier.Elite {
			e := tier
			t.elite = &e
			continue
		}
		t.normal = append(t.normal, tier)
	}
	sort.SliceStable(t.normal, func(i, j int) bool { return t.normal[i].MinRarity > t.normal[j].MinRarity })
	return t
}

// ByID looks a tier up.
func (t *Tiers) ByID(id string) (content.Tier, bool) {
	tier, ok := t.byID[id]
	return tier, ok
}

// Elite returns the elite tier, if any.
func (t *Tiers) Elite() (content.Tier, bool) {
	if t.elite == nil {
		return content.Tier{}, false
	}
	return *t.elite, true
}

// ForRarity is the non-elite tier for a rarity: the one with the highest
// MinRarity the answer reaches.
func (t *Tiers) ForRarity(rarity float64) content.Tier {
	for _, tier := range t.normal {
		if rarity >= tier.MinRarity {
			return tier
		}
	}
	return t.normal[len(t.normal)-1]
}

// Common is the tier the most popular answers land in.
func (t *Tiers) Common() content.Tier { return t.normal[len(t.normal)-1] }

// IsElite reports whether a tier id is the elite tier.
func (t *Tiers) IsElite(id string) bool { return t.elite != nil && t.elite.ID == id }

// Scored is what an answer is worth right now.
type Scored struct {
	Tier   content.Tier
	Share  float64
	Rarity float64
}

// Question decides every answer's tier for one question.
//
// With player data off - or before minPlayers have answered - it's simply the
// tier in answers.xml. With it on, each answer's share blends the autofill
// estimate (worth priorWeight players) with what players actually said:
//
//	share = (priorWeight * estimate + times_said) / (priorWeight + total_answers)
//
// and tiers are re-derived from the resulting rarities. Locked answers never
// move. Player data can demote an elite answer (lots of people knew it after
// all) but never promote one: elite needs merit.
func (t *Tiers) Question(answers []*content.Answer, counts map[string]int, total int, pd content.PlayerData) map[string]Scored {
	out := make(map[string]Scored, len(answers))
	if !pd.Enabled || total < pd.MinPlayers {
		for _, a := range answers {
			out[a.ID] = Scored{Tier: t.fileTier(a), Share: a.Share, Rarity: a.Rarity}
		}
		return out
	}
	priors := t.priors(answers)
	shares := make([]float64, len(answers))
	k := pd.PriorWeight
	for i, a := range answers {
		shares[i] = (k*priors[i] + float64(counts[a.ID])) / (k + float64(total))
	}
	rarities := Rarity(shares)
	for i, a := range answers {
		tier := t.fileTier(a)
		switch {
		case a.Locked:
		case t.IsElite(tier.ID) && rarities[i] >= t.elite.MinRarity:
		default:
			tier = t.ForRarity(rarities[i])
		}
		out[a.ID] = Scored{Tier: tier, Share: shares[i], Rarity: rarities[i]}
	}
	return out
}

func (t *Tiers) fileTier(a *content.Answer) content.Tier {
	if tier, ok := t.byID[a.Tier]; ok {
		return tier
	}
	return t.Common()
}

// priors are the pre-player-data shares. answers.xml shares are used when
// every answer has one; otherwise (hand-written files) each tier gets a
// stand-in weight - rarer tiers weigh less - normalised to sum to 1.
func (t *Tiers) priors(answers []*content.Answer) []float64 {
	out := make([]float64, len(answers))
	complete := true
	sum := 0.0
	for i, a := range answers {
		out[i] = a.Share
		sum += a.Share
		complete = complete && a.Share > 0
	}
	if complete && sum > 0 {
		for i := range out {
			out[i] /= sum
		}
		return out
	}
	weight := map[string]float64{}
	w := 1.0
	for i := len(t.normal) - 1; i >= 0; i-- { // common first
		weight[t.normal[i].ID] = w
		w *= 0.3
	}
	if t.elite != nil {
		weight[t.elite.ID] = w
	}
	sum = 0
	for i, a := range answers {
		out[i] = weight[t.fileTier(a).ID]
		sum += out[i]
	}
	for i := range out {
		out[i] /= sum
	}
	return out
}
