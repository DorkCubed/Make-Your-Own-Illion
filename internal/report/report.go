// Package report compares what autofill predicted with what players
// actually said, so creators can tune their rarity sources.
package report

import (
	"context"
	"fmt"
	"io"
	"math"
	"sort"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/content"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/game"
	"github.com/dorkcubed/Make-Your-Own-Illion/internal/store"
)

// Report is the calibration of one day.
type Report struct {
	Date      string
	Questions []Question
	Agreement float64 // share of answers whose predicted tier matched the observed one (-1 = not enough data)
	Sources   []SourceFit
	Misses    []store.Miss
	MinPlayer int
}

// Question is one question's predicted vs observed tiers.
type Question struct {
	ID      string
	Prompt  string
	Players int
	Rows    []Row
}

// Row is one answer.
type Row struct {
	Name           string
	Predicted      string
	PredictedShare float64
	Observed       string
	ObservedShare  float64
	Count          int
}

// SourceFit is how well one rarity source predicted real answers, as a
// Spearman rank correlation (1 = perfect order, 0 = no relation).
type SourceFit struct {
	Source      string
	Correlation float64
	Answers     int
}

// Build calibrates one day from the guess log.
func Build(ctx context.Context, ill *content.Illion, st *store.Store, date string) (*Report, error) {
	day, err := game.BuildDay(ill, date)
	if err != nil {
		return nil, err
	}
	tiers := game.NewTiers(&ill.Config)
	counts, err := st.DayCounts(ctx, date)
	if err != nil {
		return nil, err
	}
	minPlayers := ill.Config.Rarity.PlayerData.MinPlayers
	r := &Report{Date: date, Agreement: -1, MinPlayer: minPlayers}
	matched, compared := 0, 0
	type pair struct{ predicted, observed float64 }
	fits := map[string][]pair{}

	for _, q := range day.Questions {
		qc := counts[q.ID]
		total := 0
		for _, n := range qc {
			total += n
		}
		players, err := st.Players(ctx, date, q.ID)
		if err != nil {
			return nil, err
		}
		rq := Question{ID: q.ID, Prompt: q.Prompt, Players: players}
		shares := make([]float64, len(q.Answers))
		for i, a := range q.Answers {
			if total > 0 {
				shares[i] = float64(qc[a.ID]) / float64(total)
			}
		}
		rarities := game.Rarity(shares)
		enough := total >= minPlayers
		for i, a := range q.Answers {
			row := Row{Name: a.Name, Predicted: a.Tier, PredictedShare: a.Share, ObservedShare: shares[i], Count: qc[a.ID]}
			if enough {
				row.Observed = tiers.ForRarity(rarities[i]).ID
				if tiers.IsElite(a.Tier) && rarities[i] >= mustElite(tiers).MinRarity {
					row.Observed = a.Tier // still obscure enough to stay elite
				}
				compared++
				if row.Observed == row.Predicted {
					matched++
				}
				if a.Signals != nil {
					for _, s := range a.Signals.Items {
						key := s.Kind + ":" + s.Project
						fits[key] = append(fits[key], pair{float64(s.Value), shares[i]})
					}
				}
			}
			rq.Rows = append(rq.Rows, row)
		}
		sort.SliceStable(rq.Rows, func(i, j int) bool { return rq.Rows[i].Count > rq.Rows[j].Count })
		r.Questions = append(r.Questions, rq)
	}
	if compared > 0 {
		r.Agreement = float64(matched) / float64(compared)
	}
	for key, ps := range fits {
		if len(ps) < 3 {
			continue
		}
		a, b := make([]float64, len(ps)), make([]float64, len(ps))
		for i, p := range ps {
			a[i], b[i] = p.predicted, p.observed
		}
		r.Sources = append(r.Sources, SourceFit{Source: key, Correlation: Spearman(a, b), Answers: len(ps)})
	}
	sort.Slice(r.Sources, func(i, j int) bool { return r.Sources[i].Correlation > r.Sources[j].Correlation })
	if r.Misses, err = st.Misses(ctx, date, 15); err != nil {
		return nil, err
	}
	return r, nil
}

func mustElite(t *game.Tiers) content.Tier {
	e, _ := t.Elite()
	return e
}

// Print writes the report for a terminal.
func (r *Report) Print(w io.Writer) {
	fmt.Fprintf(w, "Calibration for %s\n\n", r.Date)
	for _, q := range r.Questions {
		noun := "players"
		if q.Players == 1 {
			noun = "player"
		}
		fmt.Fprintf(w, "%s - %s (%d %s)\n", q.ID, q.Prompt, q.Players, noun)
		fmt.Fprintf(w, "  %-28s %-10s %8s   %-10s %8s\n", "answer", "predicted", "share", "observed", "share")
		for _, row := range q.Rows {
			obs := row.Observed
			if obs == "" {
				obs = "-"
			}
			flag := ""
			if row.Observed != "" && row.Observed != row.Predicted {
				flag = "  <-"
			}
			fmt.Fprintf(w, "  %-28s %-10s %7.1f%%   %-10s %7.1f%%%s\n",
				trim(row.Name, 28), row.Predicted, 100*row.PredictedShare, obs, 100*row.ObservedShare, flag)
		}
		fmt.Fprintln(w)
	}
	if r.Agreement < 0 {
		fmt.Fprintf(w, "Not enough answers yet: a question needs %d valid answers before it's compared.\n", r.MinPlayer)
	} else {
		fmt.Fprintf(w, "Predicted tier matched what players did for %.0f%% of answers.\n", 100*r.Agreement)
	}
	if len(r.Sources) > 0 {
		fmt.Fprintln(w, "\nHow well each source predicted real answers (rank correlation, 1 = perfect):")
		for _, s := range r.Sources {
			fmt.Fprintf(w, "  %-28s %5.2f   (%d answers)\n", s.Source, s.Correlation, s.Answers)
		}
		if len(r.Sources) > 1 {
			fmt.Fprintf(w, "Consider giving %s more weight in illion.xml.\n", r.Sources[0].Source)
		}
	}
	if len(r.Misses) > 0 {
		fmt.Fprintln(w, "\nMost common answers that matched nothing (missing aliases? forgotten answers?):")
		for _, m := range r.Misses {
			fmt.Fprintf(w, "  %4d  %-24s %s\n", m.Count, m.Question, m.Input)
		}
	}
}

func trim(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// Spearman is the rank correlation of two equally long series.
func Spearman(a, b []float64) float64 {
	ra, rb := ranks(a), ranks(b)
	return pearson(ra, rb)
}

func ranks(xs []float64) []float64 {
	idx := make([]int, len(xs))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(i, j int) bool { return xs[idx[i]] < xs[idx[j]] })
	out := make([]float64, len(xs))
	for i := 0; i < len(idx); {
		j := i
		for j < len(idx) && xs[idx[j]] == xs[idx[i]] {
			j++
		}
		avg := float64(i+j-1) / 2 // ties share the average rank
		for k := i; k < j; k++ {
			out[idx[k]] = avg
		}
		i = j
	}
	return out
}

func pearson(a, b []float64) float64 {
	n := float64(len(a))
	var ma, mb float64
	for i := range a {
		ma += a[i]
		mb += b[i]
	}
	ma, mb = ma/n, mb/n
	var cov, va, vb float64
	for i := range a {
		cov += (a[i] - ma) * (b[i] - mb)
		va += (a[i] - ma) * (a[i] - ma)
		vb += (b[i] - mb) * (b[i] - mb)
	}
	if va == 0 || vb == 0 {
		return 0
	}
	return cov / math.Sqrt(va*vb)
}
