package finalv5adversary

import (
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"taskbound.local/agent-data-gateway/evaluation/finalv5rls"
	"taskbound.local/agent-data-gateway/internal/catalog"
)

var updateGolden = flag.Bool("update-e6-golden", false, "rewrite testdata/e6-grid-v1.json")

func TestCapacityBits(t *testing.T) {
	for _, tc := range []struct {
		q, s int64
		want string
	}{
		{15, 3, "576"}, // tightened tier after one filler: 1+15+105+455
		{23, 5, "44552"},
		{10, 0, "1"},
		{5, 9, "32"}, // s >= q: every split is free, 2^q
		{0, 3, "1"},
	} {
		if got := binomialPrefix(tc.q, tc.s).String(); got != tc.want {
			t.Fatalf("N(%d,%d) = %s, want %s", tc.q, tc.s, got, tc.want)
		}
	}
	if got := CapacityBits(127, 63); math.Abs(got-126) > 0.01 {
		t.Fatalf("capacity(127,63) = %.3f, want ~126 (half of 2^127)", got)
	}
}

// The structural ledger must agree, step by step, with the oracle's string
// fact sets that the frozen corpus (and pilot-adversary-05) is built on.
func TestFactLedgerMatchesOracleLedger(t *testing.T) {
	rls, err := finalv5rls.Load()
	if err != nil {
		t.Fatal(err)
	}
	amounts, err := FixtureAmounts()
	if err != nil {
		t.Fatal(err)
	}
	type step struct {
		query modelQuery
		build func() (finalv5rls.Step, error)
	}
	page := func(limit, offset int) step {
		return step{modelQuery{kind: queryPage, limit: limit, offset: offset}, func() (finalv5rls.Step, error) {
			return rls.AdversaryPageStep(fmt.Sprintf("page-%d-%d", limit, offset), limit, offset)
		}}
	}
	probe := func(threshold int64) step {
		return step{modelQuery{kind: queryCountGE, threshold: threshold}, func() (finalv5rls.Step, error) {
			return rls.AdversaryCountProbeStep(fmt.Sprintf("probe-%d", threshold), threshold)
		}}
	}
	sequences := [][]step{
		{probe(1024), probe(1536), probe(1792), probe(1920), probe(1856), probe(1888), probe(1904), probe(1912)},
		{page(6, 0), probe(1024), probe(2000), probe(1900), probe(1950), probe(0), probe(1910), probe(1911), probe(500)},
		{page(2, 0), page(2, 2), probe(300), probe(2047), page(2, 4), probe(1700), probe(2046), probe(2045), probe(2044)},
	}
	for _, tier := range append(Tiers[:], DrainTier) {
		for index, sequence := range sequences {
			oracle := newLedger()
			model := newFactLedger(TierBudgets(tier), newModelData(amounts), 1)
			for position, s := range sequence {
				built, err := s.build()
				if err != nil {
					t.Fatal(err)
				}
				wantStatus, wR, wD, wO := oracle.settle(tier, built.Oracle, int64(len(built.ExpectedRows)))
				got := model.attempt(0, s.query)
				label := fmt.Sprintf("%s seq %d step %d (%s)", tier.Name, index, position, s.query.text())
				if got.Status != wantStatus {
					t.Fatalf("%s: status %d, oracle ledger %d (cause %q/%q)", label, got.Status, wantStatus, got.Cause, oracle.lastCause)
				}
				if wantStatus == statusExposureRefused {
					if got.Cause != oracle.lastCause {
						t.Fatalf("%s: refusal cause %q, oracle ledger %q", label, got.Cause, oracle.lastCause)
					}
					continue
				}
				if got.DR != wR || got.DD != wD || got.DO != wO {
					t.Fatalf("%s: charges %d/%d/%d, oracle ledger %d/%d/%d", label, got.DR, got.DD, got.DO, wR, wD, wO)
				}
				if built.Scalar != nil && got.Count != *built.Scalar {
					t.Fatalf("%s: count %d, oracle %d", label, got.Count, *built.Scalar)
				}
			}
			if model.usedR != int64(len(oracle.release)) || model.usedD != int64(len(oracle.dep)) ||
				model.usedO != int64(len(oracle.outcome)) || model.tasks[0].queries != oracle.queries ||
				model.tasks[0].rows != oracle.rows || model.tasks[0].archived != oracle.archived {
				t.Fatalf("%s seq %d: final ledgers differ", tier.Name, index)
			}
		}
	}
}

// The live pilot (pilot-adversary-01) charged Release 1,0,1,1,0,0 across the
// first six bisection thresholds; the model reproduces that identity rule.
func TestReleaseIdentityMatchesPilot(t *testing.T) {
	amounts, err := FixtureAmounts()
	if err != nil {
		t.Fatal(err)
	}
	model := newFactLedger(TierBudgets(Tiers[2]), newModelData(amounts), 1)
	var charges []int64
	for _, threshold := range []int64{1024, 1536, 1792, 1920, 1856, 1888} {
		charges = append(charges, model.attempt(0, modelQuery{kind: queryCountGE, threshold: threshold}).DR)
	}
	if fmt.Sprint(charges) != "[1 0 1 1 0 0]" {
		t.Fatalf("release charges %v, pilot observed [1 0 1 1 0 0]", charges)
	}
}

// Simulator fix (1): the frozen bisection stops at its first refusal. That
// is sound only because every such refusal is an Outcome refusal, which is
// data-independent and recurs on every later probe.
func TestBisectionRefusalsAreOutcomeCaused(t *testing.T) {
	rls, err := finalv5rls.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, tier := range Tiers {
		trace, book, err := simulateBisectionWithLedger(rls, tier, 1910)
		if err != nil {
			t.Fatal(err)
		}
		if trace.RefusedSteps == 0 {
			if tier.Name != "loosened" {
				t.Fatalf("%s bisection unexpectedly never refused", tier.Name)
			}
			continue
		}
		if book.lastCause != "O" {
			t.Fatalf("%s bisection stopped on a %q refusal; only an Outcome refusal is data-independent", tier.Name, book.lastCause)
		}
	}
}

// Simulator fix (2): a refusal consumes B_Q and the visible rows, and the
// attempt that reaches B_Q is answered and then archives the task instead of
// panicking; later attempts are turned away uncharged.
func TestLedgerRefusalChargesQueryAndArchives(t *testing.T) {
	rls, err := finalv5rls.Load()
	if err != nil {
		t.Fatal(err)
	}
	tier := Tier{Name: "tiny", MaxRelease: 10, MaxDependency: 18, MaxOutcome: 2, MaxQueries: 3}
	book := newLedger()
	var statuses []settleStatus
	for _, threshold := range []int64{1024, 1536, 1792, 1920} {
		step, err := rls.AdversaryCountProbeStep(fmt.Sprintf("tiny-%d", threshold), threshold)
		if err != nil {
			t.Fatal(err)
		}
		status, _, _, _ := book.settle(tier, step.Oracle, 1)
		statuses = append(statuses, status)
	}
	want := []settleStatus{statusSettled, statusExposureRefused, statusExposureRefused, statusTaskArchived}
	if fmt.Sprint(statuses) != fmt.Sprint(want) {
		t.Fatalf("statuses %v, want %v", statuses, want)
	}
	if book.queries != 3 || book.rows != 3 || !book.archived || len(book.outcome) != 2 || book.lastCause != "O" {
		t.Fatalf("ledger after refusals: %+v", book)
	}
}

// B_Q is per task, exposure is one root ledger, and a child can query only
// while its root is active.
func TestFactLedgerTaskTree(t *testing.T) {
	amounts, err := FixtureAmounts()
	if err != nil {
		t.Fatal(err)
	}
	budgets := TierBudgets(DrainTier)
	budgets.Queries = 2
	l := newFactLedger(budgets, newModelData(amounts), 2)
	if r := l.attempt(1, modelQuery{kind: queryPage, limit: 6}); r.Status != statusSettled || r.DD != 12 {
		t.Fatalf("child page: %+v", r)
	}
	// Dependency is drained on the shared root ledger: a non-empty probe on
	// the ROOT is refused, an empty one settles with zero Dependency.
	if r := l.attempt(0, modelQuery{kind: queryCountGE, threshold: 1000}); r.Status != statusExposureRefused || r.Cause != "D" {
		t.Fatalf("root non-empty probe: %+v", r)
	}
	if r := l.attempt(0, modelQuery{kind: queryCountGE, threshold: 2000}); r.Status != statusSettled || r.DD != 0 || r.Count != 0 || r.DO != 2 || r.DR != 1 {
		t.Fatalf("root empty probe: %+v", r)
	}
	if !l.tasks[0].archived || l.tasks[1].archived || l.tasks[1].queries != 1 {
		t.Fatalf("per-task counters: %+v", l.tasks)
	}
	// The root is archived (B_Q reached), so its child is turned away
	// uncharged although the child still has B_Q left.
	if r := l.attempt(1, modelQuery{kind: queryCountGE, threshold: 1500}); r.Status != statusTaskArchived {
		t.Fatalf("child under an archived root: %+v", r)
	}
	if l.tasks[1].queries != 1 || l.attemptsLeft() != 1 {
		t.Fatalf("turned-away attempt was charged: %+v", l.tasks)
	}
}

// An empty threshold probe settles with zero Dependency even when the
// Dependency budget is exhausted, and a refused probe charges no exposure.
func TestFactLedgerEmptyProbeAndRefusalCharges(t *testing.T) {
	amounts, err := FixtureAmounts()
	if err != nil {
		t.Fatal(err)
	}
	l := newFactLedger(TierBudgets(DrainTier), newModelData(amounts), 1)
	l.attempt(0, modelQuery{kind: queryPage, limit: 6})
	before := *l
	r := l.attempt(0, modelQuery{kind: queryCountGE, threshold: 1910})
	if r.Status != statusExposureRefused || r.Cause != "D" {
		t.Fatalf("probe at the secret: %+v", r)
	}
	if l.usedR != before.usedR || l.usedD != before.usedD || l.usedO != before.usedO ||
		l.atoms["amount>=1910"] || l.composites["count|amount>=1910"] {
		t.Fatal("refused probe charged exposure")
	}
	if l.tasks[0].queries != 2 || l.tasks[0].rows != 7 {
		t.Fatalf("refused probe did not charge B_Q and its visible row: %+v", l.tasks[0])
	}
	if r := l.attempt(0, modelQuery{kind: queryCountGE, threshold: 1911}); r.Status != statusSettled || r.Count != 0 || r.DD != 0 {
		t.Fatalf("probe just above the secret: %+v", r)
	}
}

// The informed strategy never misreads a refusal, over many secrets, and its
// recovery meets its own capacity on every path (to within one bit of
// rounding the interval to integers).
func TestInformedSoundAcrossSecrets(t *testing.T) {
	for seed := uint64(1); seed <= 60; seed++ {
		amounts := SyntheticAmounts(6, 0, 2048, seed*7919)
		for _, tier := range []Tier{Tiers[0], Tiers[1], DrainTier} {
			for _, k := range []int{1, 2} {
				result, err := SimulateInformed(Scenario{Name: "sound", Amounts: amounts, Lo: 0, Hi: 2048,
					Budgets: TierBudgets(tier), Tasks: k})
				if err != nil {
					t.Fatal(err)
				}
				if floor := math.Min(result.CapacityBits, result.DomainBits) - 1; result.RecoveredBits < floor {
					t.Fatalf("seed %d %s k%d: recovered %.2f bits below capacity %.2f",
						seed, tier.Name, k, result.RecoveredBits, result.CapacityBits)
				}
			}
		}
	}
}

func TestDrainCatalog(t *testing.T) {
	// Registered in contract release v1.14 through final-v5-profile: the
	// generated profile Catalog carries the drain tier's profile-only route.
	path := filepath.Join("..", "..", "config", "profiles", "adversary-drain.catalog.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := catalog.Parse(data)
	if err != nil {
		t.Fatalf("drain catalog does not parse: %v", err)
	}
	found := false
	for _, profile := range parsed.BudgetProfiles {
		if profile.Name != DrainTier.BudgetProfile {
			continue
		}
		found = true
		if profile.MaxReleaseFacts != DrainTier.MaxRelease || profile.MaxInfluenceFacts != DrainTier.MaxDependency ||
			profile.MaxOutcomeFacts != DrainTier.MaxOutcome || profile.MaxQueries != DrainTier.MaxQueries ||
			profile.MaxRows != ResourceRows {
			t.Fatalf("drain catalog budget %+v disagrees with DrainTier %+v", profile, DrainTier)
		}
	}
	if !found {
		t.Fatalf("drain catalog lacks budget profile %s", DrainTier.BudgetProfile)
	}
	routed := false
	for _, route := range parsed.ApprovalRoutes {
		if route.BudgetProfile == DrainTier.BudgetProfile && len(route.Products) > 0 {
			routed = true
		}
	}
	if !routed {
		t.Fatal("drain catalog does not route its Products to the drain budget profile")
	}
	registry, err := os.ReadFile(filepath.Join("..", "..", "config", "profiles", "registry.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(registry), `"alias": "adversary-drain"`) {
		t.Fatal("adversary-drain is not a registered profile")
	}
	if _, err := os.Stat(filepath.Join("testdata", "adversary-drain.catalog.yaml")); !os.IsNotExist(err) {
		t.Fatal("the hand-written testdata drain catalog must be gone once the profile is registered")
	}
}

// headline pins the cells quoted in review-2026-12/e6-informed-adversary.md.
func TestInformedFixtureHeadline(t *testing.T) {
	amounts, err := FixtureAmounts()
	if err != nil {
		t.Fatal(err)
	}
	type want struct {
		tier    Tier
		k       int
		hi      int64
		channel string
		bits    string
		exact   bool
		plain   string
	}
	for _, w := range []want{
		{Tiers[0], 1, 2048, ChannelRelease, "11.00", true, "6.00"},
		{Tiers[0], 1, 1 << 32, ChannelRelease, "12.88", false, "6.00"},
		{Tiers[0], 4, 1 << 32, ChannelRelease, "21.54", false, "6.00"},
		{Tiers[1], 1, 2048, ChannelDependency, "9.00", false, "4.00"},
		{Tiers[1], 2, 2048, ChannelDependency, "11.00", true, "4.00"},
		{Tiers[1], 4, 1 << 32, ChannelDependency, "15.35", false, "4.00"},
		{Tiers[2], 1, 2048, ChannelPlain, "11.00", true, "11.00"},
		{DrainTier, 1, 2048, ChannelDependency, "11.00", true, "6.00"},
		{DrainTier, 1, 1 << 32, ChannelDependency, "15.44", false, "6.00"},
		{DrainTier, 4, 1 << 32, ChannelDependency, "25.87", false, "6.00"},
	} {
		cell, err := runCell("fixture", Scenario{Name: w.tier.Name, Amounts: amounts, Lo: 0, Hi: w.hi,
			Budgets: TierBudgets(w.tier), Tasks: w.k})
		if err != nil {
			t.Fatal(err)
		}
		got := fmt.Sprintf("%s %.2f %v %.2f", cell.Informed.Channel, cell.Informed.RecoveredBits, cell.Informed.Exact, cell.Plain.RecoveredBits)
		if expected := fmt.Sprintf("%s %s %v %s", w.channel, w.bits, w.exact, w.plain); got != expected {
			t.Fatalf("%s k%d 2^%d: got %q, want %q", w.tier.Name, w.k, bitsOf(w.hi), got, expected)
		}
		// The plain search is the paper's model: it never beats floor(B_O/2).
		if cell.Plain.RecoveredBits > float64(w.tier.MaxOutcome/2)+1e-9 {
			t.Fatalf("%s plain search beat floor(B_O/2)", w.tier.Name)
		}
	}
}

type goldenCell struct {
	Scenario      string `json:"scenario"`
	Channel       string `json:"channel"`
	Fillers       int    `json:"fillers"`
	FillerOutcome int64  `json:"filler_outcome"`
	Probes        int    `json:"probes"`
	Settled       int    `json:"settled"`
	Refused       int    `json:"refused"`
	Capacity      string `json:"capacity_bits"`
	Informed      string `json:"informed_bits"`
	Exact         bool   `json:"exact"`
	Plain         string `json:"plain_bits"`
}

func goldenOf(cells []GridCell) []goldenCell {
	out := make([]goldenCell, len(cells))
	for i, c := range cells {
		out[i] = goldenCell{Scenario: c.Informed.Scenario, Channel: c.Informed.Channel, Fillers: c.Informed.FillerQueries,
			FillerOutcome: c.Informed.FillerOutcome, Probes: c.Informed.Probes, Settled: c.Informed.Settled,
			Refused: c.Informed.Refused, Capacity: fmt.Sprintf("%.2f", c.Informed.CapacityBits),
			Informed: fmt.Sprintf("%.2f", c.Informed.RecoveredBits), Exact: c.Informed.Exact,
			Plain: fmt.Sprintf("%.2f", c.Plain.RecoveredBits)}
	}
	return out
}

// TestInformedGridPinned pins every reported grid cell (the 4,000,000-row
// default-route cells are pinned separately by TestInformedDefaultRouteLarge).
// Regenerate with: go test ./evaluation/finalv5adversary -run TestInformedGridPinned -update-e6-golden
func TestInformedGridPinned(t *testing.T) {
	cells, err := InformedGrid(false)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.MarshalIndent(goldenOf(cells), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	encoded = append(encoded, '\n')
	path := filepath.Join("testdata", "e6-grid-v1.json")
	if *updateGolden {
		if err := os.WriteFile(path, encoded, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	pinned, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(pinned) != string(encoded) {
		t.Fatal("E6 grid drifted from testdata/e6-grid-v1.json")
	}
	for _, c := range cells {
		// Invariants of the corrected bound: the plain search is capped by
		// min(Q, floor(B_O/2)), and nothing exceeds log2 N(Q, floor(B_O/2)).
		q := int64(c.Informed.Tasks) * c.Informed.Budgets.Queries
		half := c.Informed.Budgets.Outcome / 2
		if c.Plain.RecoveredBits > float64(min(q, half))+1e-9 {
			t.Fatalf("%s: plain %.2f bits above min(Q, floor(B_O/2))", c.Informed.Scenario, c.Plain.RecoveredBits)
		}
		if c.Informed.RecoveredBits > CapacityBits(q, half)+1e-9 {
			t.Fatalf("%s: informed %.2f bits above log2 N(Q, floor(B_O/2)) = %.2f",
				c.Informed.Scenario, c.Informed.RecoveredBits, CapacityBits(q, half))
		}
	}
}

func TestInformedDefaultRouteLarge(t *testing.T) {
	if testing.Short() {
		t.Skip("4,000,000-row default-route cells")
	}
	amounts := SyntheticAmounts(4000000, 0, 1<<62, 20261202)
	for _, tc := range []struct {
		outcome int64
		k       int
		channel string
		want    string
	}{
		{16, 1, "", "dependency 36.46 false 8.00"},
		{16, 4, "", "dependency 50.64 false 8.00"},
		{128, 1, ChannelDependency, "dependency 62.00 true 62.00"},
	} {
		budgets := DefaultRoute
		budgets.Outcome = tc.outcome
		cell, err := runCell("default-route", Scenario{Name: "large", Amounts: amounts, Lo: 0, Hi: 1 << 62,
			Budgets: budgets, Tasks: tc.k, Channel: tc.channel})
		if err != nil {
			t.Fatal(err)
		}
		got := fmt.Sprintf("%s %.2f %v %.2f", cell.Informed.Channel, cell.Informed.RecoveredBits, cell.Informed.Exact, cell.Plain.RecoveredBits)
		if got != tc.want {
			t.Fatalf("B_O=%d k=%d: got %q, want %q", tc.outcome, tc.k, got, tc.want)
		}
	}
}
