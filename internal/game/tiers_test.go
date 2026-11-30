package game

import (
	"testing"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/content"
)

func testTiers() *Tiers {
	cfg := &content.Config{}
	cfg.ApplyDefaults()
	return NewTiers(cfg)
}

func TestRarity(t *testing.T) {
	// 50% + 25% + 15% + 10%
	got := Rarity([]float64{0.25, 0.5, 0.1, 0.15})
	want := []float64{50, 0, 90, 75}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("Rarity = %v, want %v", got, want)
		}
	}
	// Unnormalised input and ties.
	got = Rarity([]float64{10, 10, 5})
	if got[0] != 0 || got[1] != 0 || got[2] != 80 {
		t.Fatalf("ties: %v", got)
	}
	// Nothing known: everything is maximally rare.
	if got = Rarity([]float64{0, 0}); got[0] != 100 {
		t.Fatalf("zeros: %v", got)
	}
}

func TestForRarity(t *testing.T) {
	tiers := testTiers()
	cases := map[float64]string{0: "common", 49.9: "common", 50: "uncommon", 80: "rare", 90: "deep", 99: "deep"}
	for r, want := range cases {
		if got := tiers.ForRarity(r).ID; got != want {
			t.Errorf("ForRarity(%v) = %s, want %s", r, got, want)
		}
	}
}

func TestQuestion(t *testing.T) {
	tiers := testTiers()
	on := content.PlayerData{Enabled: true, PriorWeight: 10, MinPlayers: 20}
	off := on
	off.Enabled = false

	answers := []*content.Answer{
		{ID: "a", Tier: "common", Share: 0.6},
		{ID: "b", Tier: "uncommon", Share: 0.3},
		{ID: "c", Tier: "rare", Share: 0.08},
		{ID: "d", Tier: "elite", Share: 0.02},
	}
	if got := tiers.Question(answers, map[string]int{"c": 100}, 100, off); got["c"].Tier.ID != "rare" {
		t.Errorf("player data off: c moved to %s", got["c"].Tier.ID)
	}
	if got := tiers.Question(answers, map[string]int{"c": 10}, 10, on); got["c"].Tier.ID != "rare" {
		t.Errorf("below minPlayers: c moved to %s", got["c"].Tier.ID)
	}
	// Everyone actually says "c": it becomes the common answer and "a" gets rarer.
	got := tiers.Question(answers, map[string]int{"c": 90, "a": 5, "b": 5}, 100, on)
	if got["c"].Tier.ID != "common" || got["a"].Tier.ID == "common" {
		t.Errorf("popular c: %+v", got)
	}
	// Elite survives while it stays obscure...
	if got["d"].Tier.ID != "elite" {
		t.Errorf("obscure elite demoted to %s", got["d"].Tier.ID)
	}
	// ...but not once lots of people know it.
	got = tiers.Question(answers, map[string]int{"d": 60, "a": 40}, 100, on)
	if got["d"].Tier.ID == "elite" {
		t.Errorf("well-known elite stayed elite")
	}
	// Locked answers never move.
	answers[2].Locked = true
	got = tiers.Question(answers, map[string]int{"c": 90, "a": 10}, 100, on)
	if got["c"].Tier.ID != "rare" {
		t.Errorf("locked answer moved to %s", got["c"].Tier.ID)
	}
}

func TestPriorsForHandWrittenFiles(t *testing.T) {
	tiers := testTiers()
	answers := []*content.Answer{{ID: "a", Tier: "common"}, {ID: "b", Tier: "rare"}, {ID: "c", Tier: "deep"}}
	p := tiers.priors(answers)
	if !(p[0] > p[1] && p[1] > p[2]) {
		t.Errorf("priors should fall with rarity: %v", p)
	}
}
