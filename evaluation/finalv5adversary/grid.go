package finalv5adversary

import (
	"fmt"
	"strings"

	"taskbound.local/agent-data-gateway/evaluation/finalv5rls"
)

// GridCell is one reported E6 cell: the informed adversary's best plan next
// to the plain (no-drain) search that the paper's floor(B_O/2) sentence models.
type GridCell struct {
	Group    string         `json:"group"`
	Informed InformedResult `json:"informed"`
	Plain    InformedResult `json:"plain"`
}

// FixtureAmounts is the frozen RLS fixture's policy-visible sales rows in
// receipt_no order (secret = max = 1910).
func FixtureAmounts() ([]int64, error) {
	rls, err := finalv5rls.Load()
	if err != nil {
		return nil, err
	}
	sales, err := rls.AdversarySalesRows()
	if err != nil {
		return nil, err
	}
	amounts := make([]int64, len(sales))
	for i, row := range sales {
		amounts[i] = row.Amount
	}
	return amounts, nil
}

func runCell(group string, scenario Scenario) (GridCell, error) {
	informed, err := SimulateInformed(scenario)
	if err != nil {
		return GridCell{}, err
	}
	plainScenario := scenario
	plainScenario.Channel = ChannelPlain
	plain, err := SimulateInformed(plainScenario)
	if err != nil {
		return GridCell{}, err
	}
	return GridCell{Group: group, Informed: informed, Plain: plain}, nil
}

// InformedGrid is the E6 grid reported in
// review-2026-12/e6-informed-adversary.md and pinned by
// TestInformedGridPinned. includeLarge adds the 4,000,000-row default-route
// cells (about 1 GiB of transient memory and a few seconds).
func InformedGrid(includeLarge bool) ([]GridCell, error) {
	var cells []GridCell
	add := func(group string, scenario Scenario) error {
		cell, err := runCell(group, scenario)
		if err != nil {
			return err
		}
		cells = append(cells, cell)
		return nil
	}
	fixture, err := FixtureAmounts()
	if err != nil {
		return nil, err
	}
	// A: the frozen fixture and tiers, plus the drain tier, k = 1, 2, 4.
	for _, tier := range append(Tiers[:], DrainTier, TightQTier) {
		for _, k := range []int{1, 2, 4} {
			for _, hi := range []int64{BisectionHi, 1 << 32} {
				name := fmt.Sprintf("fixture/%s/k%d/2^%d", tier.Name, k, bitsOf(hi))
				if err := add("fixture", Scenario{Name: name, Amounts: fixture, Lo: BisectionLo, Hi: hi,
					Budgets: TierBudgets(tier), Tasks: k}); err != nil {
					return nil, err
				}
			}
		}
	}
	// B: synthetic relations, 32-bit secret domain.
	for _, n := range []int{6, 64, 1024} {
		amounts := SyntheticAmounts(n, 0, 1<<32, 20261201)
		for _, bq := range []int64{16, 24, 128} {
			for _, bo := range []int64{8, 12, 24, 128} {
				for _, dep := range []int64{int64(2 * n), int64(3 * n)} {
					for _, k := range []int{1, 4} {
						budgets := Budgets{Name: "synthetic", Release: int64(n) + 8, Dependency: dep,
							Outcome: bo, Queries: bq, Rows: 400000}
						name := fmt.Sprintf("synthetic/n%d/Q%d/O%d/D%d/k%d", n, bq, bo, dep, k)
						if err := add("synthetic", Scenario{Name: name, Amounts: amounts, Lo: 0, Hi: 1 << 32,
							Budgets: budgets, Tasks: k}); err != nil {
							return nil, err
						}
					}
				}
			}
		}
	}
	// C: the default route B_O = B_Q = 128 (B_D = 8,000,000), 62-bit secret.
	sizes := []int{6, 1024}
	if includeLarge {
		sizes = append(sizes, 4000000)
	}
	for _, n := range sizes {
		amounts := SyntheticAmounts(n, 0, 1<<62, 20261202)
		for _, bo := range []int64{128, 16} {
			for _, k := range []int{1, 2, 4} {
				budgets := DefaultRoute
				budgets.Outcome = bo
				if bo != DefaultRoute.Outcome {
					budgets.Name = fmt.Sprintf("default-route-O%d", bo)
				}
				name := fmt.Sprintf("%s/n%d/k%d", budgets.Name, n, k)
				if err := add("default-route", Scenario{Name: name, Amounts: amounts, Lo: 0, Hi: 1 << 62,
					Budgets: budgets, Tasks: k}); err != nil {
					return nil, err
				}
			}
		}
	}
	// D: the default route with the Dependency channel forced, to show its
	// capacity where the plain search already recovers the 62-bit domain.
	if includeLarge {
		amounts := SyntheticAmounts(4000000, 0, 1<<62, 20261202)
		if err := add("default-route-forced", Scenario{Name: "default-route/n4000000/k1/forced-dependency",
			Amounts: amounts, Lo: 0, Hi: 1 << 62, Budgets: DefaultRoute, Tasks: 1, Channel: ChannelDependency}); err != nil {
			return nil, err
		}
	}
	return cells, nil
}

func bitsOf(hi int64) int {
	bits := 0
	for v := hi; v > 1; v >>= 1 {
		bits++
	}
	return bits
}

// FormatGridMarkdown renders cells as one Markdown table.
func FormatGridMarkdown(cells []GridCell) string {
	var b strings.Builder
	b.WriteString("| cell | n | B_R | B_D | B_O | B_Q | k | floor(B_O/2) | plain bits | informed channel | fillers (Q/O) | probes (settled/refused) | capacity bits | informed bits | bound log2 N(kB_Q, floor(B_O/2)) | exact |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|---:|---|---|---|---:|---:|---:|---|\n")
	for _, c := range cells {
		i, p := c.Informed, c.Plain
		exact := ""
		if i.Exact {
			exact = "yes"
		}
		fmt.Fprintf(&b, "| %s | %d | %d | %d | %d | %d | %d | %d | %.2f | %s | %d/%d | %d (%d/%d) | %.2f | %.2f | %.2f | %s |\n",
			i.Scenario, i.Rows, i.Budgets.Release, i.Budgets.Dependency, i.Budgets.Outcome, i.Budgets.Queries, i.Tasks,
			i.HalfOutcome, p.RecoveredBits, i.Channel, i.FillerQueries, i.FillerOutcome, i.Probes, i.Settled, i.Refused,
			i.CapacityBits, i.RecoveredBits, i.BoundBits, exact)
	}
	return b.String()
}
