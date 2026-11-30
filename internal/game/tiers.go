// Package game holds the rules: which tier an answer is in, how player data
// moves it, and how a day's questions are matched.
package game

import (
	"math"
	"sort"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/content"
)

// Tiers answers "which tier is this share in?" for one game.
type Tiers struct {
	normal []content.Tier // non-elite, most common first (highest MinShare first)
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
	sort.SliceStable(t.normal, func(i, j int) bool { return t.normal[i].MinShare > t.normal[j].MinShare })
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

// ForShare is the non-elite tier for a share of players. The rarest tier
// catches everything below the others.
func (t *Tiers) ForShare(share float64) content.Tier {
	for _, tier := range t.normal {
		if share >= tier.MinShare {
			return tier
		}
	}
	return t.normal[len(t.normal)-1]
}

// Representative is a typical share for a tier, used as the prior for
// hand-written answers that have no share of their own.
func (t *Tiers) Representative(id string) float64 {
	if t.elite != nil && id == t.elite.ID {
		return t.elite.MaxShare / 2
	}
	for i, tier := range t.normal {
		if tier.ID != id {
			continue
		}
		upper := 1.0
		if i > 0 {
			upper = t.normal[i-1].MinShare
		}
		if tier.MinShare <= 0 {
			return upper / 3
		}
		return math.Sqrt(tier.MinShare * upper)
	}
	return 0
}

// PriorShare is what we believe an answer's share is before any players
// answer. The tier in answers.xml is the truth: a share that disagrees with
// it (because a human re-tiered the answer) is replaced by the tier's
// representative share.
func (t *Tiers) PriorShare(a *content.Answer) float64 {
	if a.Share > 0 {
		if t.elite != nil && a.Tier == t.elite.ID {
			if a.Share <= t.elite.MaxShare {
				return a.Share
			}
		} else if t.ForShare(a.Share).ID == a.Tier {
			return a.Share
		}
	}
	return t.Representative(a.Tier)
}

// Effective is the tier an answer is worth right now. With player data off
// it is simply the tier in answers.xml. With it on, the prior share is
// blended with what players actually said:
//
//	share = (priorWeight * prior + count) / (priorWeight + total)
//
// so early on the prior dominates and real answers take over as they pile up.
// Locked answers never move. Player data can demote an elite answer (lots of
// people knew it after all) but never promote one - elite needs merit.
func (t *Tiers) Effective(a *content.Answer, count, total int, pd content.PlayerData) (content.Tier, float64) {
	fileTier, ok := t.byID[a.Tier]
	if !ok {
		fileTier = t.normal[len(t.normal)-1]
	}
	prior := t.PriorShare(a)
	if !pd.Enabled || a.Locked || total < pd.MinPlayers {
		return fileTier, prior
	}
	k := pd.PriorWeight
	share := (k*prior + float64(count)) / (k + float64(total))
	if t.elite != nil && fileTier.ID == t.elite.ID && share <= t.elite.MaxShare {
		return fileTier, share
	}
	return t.ForShare(share), share
}
