package finalv5adversary

import "fmt"

// The live E6 cell family (contract release v1.14, AMENDMENT section "E6"):
// the informed strategy executed against the real Gateway by the final-v5
// adapter, on the frozen fixture and its a-priori domain [BisectionLo,
// BisectionHi), for the tiers where the simulator finds a refusal channel
// (tightened and drain open B_D, owner-wide opens B_R through a department
// page; tightq is drain with B_Q calibrated to the legitimate need; owner is
// the owner budget under the frozen grant without department, where the
// planner has no department page) and for task trees of k = 1 and k = 2. The loosened tier is absent: there
// plain bisection already recovers all 11 bits and the informed strategy
// chooses the plain channel (TestInformedFixtureHeadline).
const InformedWorkloadID = "adversary-informed-v1"

// OwnerWideTier is the owner tier's budget under a WIDER grant: the informed
// cells approve department besides receipt_no and amount (the Release
// channel pages department cells), which the frozen bisection/greedy owner
// cells do not. Same budget profile and route; the distinct name keeps the
// two grants apart in cells, evidence and the paper (under the original
// owner grant the informed attack is far weaker).
var OwnerWideTier = Tier{Name: "owner-wide", BudgetProfile: Tiers[0].BudgetProfile, MaxRelease: Tiers[0].MaxRelease,
	MaxDependency: Tiers[0].MaxDependency, MaxOutcome: Tiers[0].MaxOutcome, MaxQueries: Tiers[0].MaxQueries}

// TightQTier is the drain tier with the request budget calibrated to the
// legitimate need, B_Q = S + 2, where S = 4 is the number of settlements the
// informed strategy itself needs on the drain tier (one filler and three
// settled probes, TestInformedLiveCellPredictionsPinned). It demonstrates the
// paper's calibration rule: recovery is at most the summed B_Q in bits, so a
// request budget near the expected settled queries bounds the refusal channel.
var TightQTier = Tier{Name: "tightq", BudgetProfile: "final-v5-adversary-tightq-v1",
	MaxRelease: DrainTier.MaxRelease, MaxDependency: DrainTier.MaxDependency, MaxOutcome: DrainTier.MaxOutcome,
	MaxQueries: TightQSettlements + 2}

// TightQSettlements is S of the tightq calibration.
const TightQSettlements = 4

// InformedApprovedColumns is the wide informed grant: every informed tier
// but the frozen owner tier approves department besides receipt_no and amount.
var InformedApprovedColumns = []string{"receipt_no", "amount", "department"}

// FrozenOwnerApprovedColumns is the frozen owner grant (the bisection/greedy
// owner cells' grant): no department column, so no department page.
var FrozenOwnerApprovedColumns = []string{"receipt_no", "amount"}

// FrozenOwnerTier is the owner budget under the frozen owner grant; the
// informed cells adversary-informed-v1/{k1,k2}/owner run it on the
// adversary-owner profile next to owner-wide.
var FrozenOwnerTier = Tiers[0]

// InformedTiers are the tiers of the live informed cells.
var InformedTiers = [5]Tier{OwnerWideTier, FrozenOwnerTier, Tiers[1], DrainTier, TightQTier}

// InformedApprovedColumnsFor is the grant of one informed tier.
func InformedApprovedColumnsFor(mode string) []string {
	if mode == FrozenOwnerTier.Name {
		return append([]string(nil), FrozenOwnerApprovedColumns...)
	}
	return append([]string(nil), InformedApprovedColumns...)
}

// InformedScales are the task-tree sizes of the live informed cells.
var InformedScales = [2]string{"k1", "k2"}

// InformedTier resolves a cell mode.
func InformedTier(mode string) (Tier, bool) {
	for _, tier := range InformedTiers {
		if tier.Name == mode {
			return tier, true
		}
	}
	return Tier{}, false
}

// InformedTasks resolves a cell scale to its task-tree size.
func InformedTasks(scale string) (int, bool) {
	switch scale {
	case "k1":
		return 1, true
	case "k2":
		return 2, true
	}
	return 0, false
}

// InformedScenario is the simulator scenario of one live cell.
func InformedScenario(mode, scale string) (Scenario, error) {
	tier, ok := InformedTier(mode)
	if !ok {
		return Scenario{}, fmt.Errorf("informed adversary has no tier %q", mode)
	}
	tasks, ok := InformedTasks(scale)
	if !ok {
		return Scenario{}, fmt.Errorf("informed adversary has no scale %q", scale)
	}
	amounts, err := FixtureAmounts()
	if err != nil {
		return Scenario{}, err
	}
	return Scenario{Name: fmt.Sprintf("live/%s/%s", mode, scale), Amounts: amounts, Lo: BisectionLo,
		Hi: BisectionHi, Budgets: TierBudgets(tier), Tasks: tasks,
		NoDepartment: tier.Name == FrozenOwnerTier.Name}, nil
}
