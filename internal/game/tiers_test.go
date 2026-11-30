package game

import (
	"math"
	"testing"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/content"
)

func testTiers() *Tiers {
	cfg := &content.Config{}
	cfg.ApplyDefaults()
	return NewTiers(cfg)
}

func TestForShare(t *testing.T) {
	tiers := testTiers()
	cases := map[float64]string{0.5: "common", 0.06: "common", 0.03: "uncommon", 0.01: "rare", 0.001: "deep", 0: "deep"}
	for share, want := range cases {
		if got := tiers.ForShare(share).ID; got != want {
			t.Errorf("ForShare(%v) = %s, want %s", share, got, want)
		}
	}
}

func TestRepresentativeStaysInTier(t *testing.T) {
	tiers := testTiers()
	for _, id := range []string{"common", "uncommon", "rare", "deep"} {
		if got := tiers.ForShare(tiers.Representative(id)).ID; got != id {
			t.Errorf("Representative(%s) lands in %s", id, got)
		}
	}
}

func TestPriorShareRespectsHumanTier(t *testing.T) {
	tiers := testTiers()
	// autofill said 10% (common) but a human moved it to rare: the tier wins.
	a := &content.Answer{Tier: "rare", Share: 0.10}
	if got := tiers.PriorShare(a); tiers.ForShare(got).ID != "rare" {
		t.Errorf("prior %v is not rare", got)
	}
	b := &content.Answer{Tier: "common", Share: 0.10}
	if got := tiers.PriorShare(b); got != 0.10 {
		t.Errorf("prior = %v, want 0.10", got)
	}
}

func TestEffective(t *testing.T) {
	tiers := testTiers()
	on := content.PlayerData{Enabled: true, PriorWeight: 50, MinPlayers: 20}
	off := on
	off.Enabled = false

	rare := &content.Answer{Tier: "rare", Share: 0.01}
	if tier, _ := tiers.Effective(rare, 90, 100, off); tier.ID != "rare" {
		t.Errorf("player data off: tier moved to %s", tier.ID)
	}
	if tier, _ := tiers.Effective(rare, 5, 10, on); tier.ID != "rare" {
		t.Errorf("below minPlayers: tier moved to %s", tier.ID)
	}
	// 40 of 100 players said it: (50*0.01 + 40) / 150 = 0.27 -> common
	tier, share := tiers.Effective(rare, 40, 100, on)
	if tier.ID != "common" || math.Abs(share-0.27) > 0.001 {
		t.Errorf("popular answer: got %s @ %.3f", tier.ID, share)
	}
	// Nobody said a "common" answer across 1000 guesses -> it drifts rarer.
	common := &content.Answer{Tier: "common", Share: 0.10}
	if tier, _ := tiers.Effective(common, 0, 1000, on); tier.ID == "common" {
		t.Errorf("unpopular answer stayed common")
	}
	locked := &content.Answer{Tier: "rare", Share: 0.01, Locked: true}
	if tier, _ := tiers.Effective(locked, 90, 100, on); tier.ID != "rare" {
		t.Errorf("locked answer moved to %s", tier.ID)
	}
	elite := &content.Answer{Tier: "elite", Share: 0.004}
	if tier, _ := tiers.Effective(elite, 1, 100, on); tier.ID != "elite" {
		t.Errorf("rarely-said elite answer demoted to %s", tier.ID)
	}
	if tier, _ := tiers.Effective(elite, 30, 100, on); tier.ID == "elite" {
		t.Errorf("widely-known elite answer stayed elite")
	}
}
