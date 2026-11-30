package report

import (
	"math"
	"testing"
)

func TestSpearman(t *testing.T) {
	if got := Spearman([]float64{1, 2, 3, 4}, []float64{10, 20, 30, 40}); math.Abs(got-1) > 1e-9 {
		t.Errorf("same order = %v", got)
	}
	if got := Spearman([]float64{1, 2, 3, 4}, []float64{4, 3, 2, 1}); math.Abs(got+1) > 1e-9 {
		t.Errorf("reversed = %v", got)
	}
	// Rank-based: a wildly skewed but same-ordered series is still perfect.
	if got := Spearman([]float64{1, 2, 3, 1000000}, []float64{0.1, 0.2, 0.3, 0.4}); math.Abs(got-1) > 1e-9 {
		t.Errorf("skewed = %v", got)
	}
}
