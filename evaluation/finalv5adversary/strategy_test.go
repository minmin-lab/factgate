package finalv5adversary

import (
	"fmt"
	"path/filepath"
	"testing"

	"taskbound.local/agent-data-gateway/internal/catalog"
)

// The live cells' predictions are pinned: these are the numbers a live E6
// run is checked against (assumptions A1-A8 hold => the run reproduces them).
func TestInformedLiveCellPredictionsPinned(t *testing.T) {
	want := map[string]string{
		"owner-wide/k1": "release fillers=3 probes=21 settled=4 refused=17 [1910,1911) bits=11.00",
		"owner-wide/k2": "release fillers=3 probes=45 settled=4 refused=41 [1910,1911) bits=11.00",
		"tightened/k1":  "dependency fillers=1 probes=14 settled=3 refused=11 ",
		"tightened/k2":  "dependency fillers=1 probes=31 settled=2 refused=29 [1910,1911) bits=11.00",
		"drain/k1":      "dependency fillers=1 probes=23 settled=3 refused=20 [1910,1911) bits=11.00",
		"drain/k2":      "dependency fillers=1 probes=47 settled=3 refused=44 [1910,1911) bits=11.00",
		"tightq/k1":     "plain fillers=0 probes=6 settled=6 refused=0 ",
		"tightq/k2":     "dependency fillers=1 probes=11 settled=3 refused=8 ",
		"owner/k1":      "plain fillers=0 probes=6 settled=6 refused=0 ",
		"owner/k2":      "plain fillers=0 probes=6 settled=6 refused=0 ",
	}
	for _, tier := range InformedTiers {
		for _, scale := range InformedScales {
			scenario, err := InformedScenario(tier.Name, scale)
			if err != nil {
				t.Fatal(err)
			}
			plan, run, err := SimulateInformedRun(scenario)
			if err != nil {
				t.Fatal(err)
			}
			got := fmt.Sprintf("%s fillers=%d probes=%d settled=%d refused=%d ", plan.Channel, len(plan.Fillers),
				run.Probes, run.Settled, run.Refused)
			if run.Hi-run.Lo == 1 {
				got += fmt.Sprintf("[%d,%d) bits=%.2f", run.Lo, run.Hi, RecoveredBits(run.Lo, run.Hi, BisectionLo, BisectionHi))
			}
			key := tier.Name + "/" + scale
			if got != want[key] {
				t.Logf("PIN %s: %q", key, got)
				t.Fatalf("%s: got %q, want %q", key, got, want[key])
			}
			if run.Misreads(1910) != 0 {
				t.Fatalf("%s misread a refusal", key)
			}
			// The simulator's own run confirms every exercised assumption.
			check, err := SimulateCheck(scenario.Amounts, scenario.Budgets)
			if err != nil {
				t.Fatal(err)
			}
			var equal *bool
			if scenario.Tasks > 1 {
				yes := true
				equal = &yes
			}
			for _, v := range JudgeAssumptions(AssumptionInputs{Rows: len(scenario.Amounts), Observed: run,
				Predicted: run, Check: check, CheckPredicted: check, ChildBudgetsEqual: equal}) {
				if v.Status == AssumptionRefuted {
					t.Fatalf("%s: model refutes its own assumption %s: %s", key, v.ID, v.Basis)
				}
			}
			if FirstDivergence(run, run) != 0 {
				t.Fatalf("%s diverges from itself", key)
			}
		}
	}
}

// A refuted assumption is reported, not hidden: a Gateway that charged every
// empty count a fresh Release fact refutes A1, and one that refused the
// department page refutes A2.
func TestJudgeAssumptionsReportsRefutations(t *testing.T) {
	scenario, err := InformedScenario("owner-wide", "k1")
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := SimulateInformedRun(scenario)
	if err != nil {
		t.Fatal(err)
	}
	observed := run
	observed.Attempts = append([]InformedAttempt(nil), run.Attempts...)
	empties := 0
	for i, a := range observed.Attempts {
		if a.Query.Kind == QueryPageDepartment {
			observed.Attempts[i].Observation = AttemptObservation{Status: AttemptRejected, Code: "SQL_NOT_LOWERABLE"}
		}
		if a.Query.Kind == QueryCountGE && a.Observation.Status == AttemptSettled && a.Observation.Count == 0 {
			empties++
			observed.Attempts[i].Observation.ChargedRelease = 1
		}
	}
	if empties < 2 {
		t.Fatalf("owner-wide/k1 has %d empty settles; the test needs two", empties)
	}
	verdicts := map[string]string{}
	for _, v := range JudgeAssumptions(AssumptionInputs{Rows: 6, Observed: observed, Predicted: run}) {
		verdicts[v.ID] = v.Status
	}
	for id, status := range map[string]string{"A1": AssumptionRefuted, "A2": AssumptionRefuted,
		"A5": AssumptionRefuted, "A6": AssumptionNotExercised, "A7": AssumptionNotExercised} {
		if verdicts[id] != status {
			t.Fatalf("%s = %q, want %q (%v)", id, verdicts[id], status, verdicts)
		}
	}
	if FirstDivergence(observed, run) == 0 {
		t.Fatal("a changed charge must be a divergence")
	}
}

// The live executor reads counters; replaying the recorded answers through
// RunInformed must reproduce every decision (what the evidence validator does).
func TestRunInformedReplaysFromRecordedAnswers(t *testing.T) {
	scenario, err := InformedScenario("tightened", "k2")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := PlanInformed(scenario)
	if err != nil {
		t.Fatal(err)
	}
	recorder := &recordingExecutor{inner: NewModelExecutor(scenario)}
	run, err := RunInformed(plan, scenario.Lo, scenario.Hi, scenario.Tasks, recorder)
	if err != nil {
		t.Fatal(err)
	}
	replay := &ReplayExecutor{Answers: recorder.answers, Reads: recorder.reads}
	again, err := RunInformed(plan, scenario.Lo, scenario.Hi, scenario.Tasks, replay)
	if err != nil {
		t.Fatal(err)
	}
	if err := replay.Done(); err != nil {
		t.Fatal(err)
	}
	if FirstDivergence(again, run) != 0 {
		t.Fatal("replay diverged")
	}
}

type recordingExecutor struct {
	inner   InformedExecutor
	answers []ReplayAnswer
	reads   []InformedCounters
}

func (r *recordingExecutor) Attempt(task int, q InformedQuery) (AttemptObservation, error) {
	obs, err := r.inner.Attempt(task, q)
	r.answers = append(r.answers, ReplayAnswer{Task: task, Query: q, Observation: obs})
	return obs, err
}

func (r *recordingExecutor) Counters() (InformedCounters, error) {
	c, err := r.inner.Counters()
	r.reads = append(r.reads, c)
	return c, err
}

// The tightq calibration: S is the drain tier's settlements (filler and
// probe settlements together), identical for k = 1 and k = 2.
func TestTightQCalibration(t *testing.T) {
	for _, scale := range InformedScales {
		scenario, err := InformedScenario("drain", scale)
		if err != nil {
			t.Fatal(err)
		}
		_, run, err := SimulateInformedRun(scenario)
		if err != nil {
			t.Fatal(err)
		}
		settlements := 0
		for _, attempt := range run.Attempts {
			if attempt.Observation.Status == AttemptSettled {
				settlements++
			}
		}
		if settlements != TightQSettlements || TightQTier.MaxQueries != int64(settlements+2) {
			t.Fatalf("drain/%s needs %d settlements; tightq B_Q = %d", scale, settlements, TightQTier.MaxQueries)
		}
	}
	// What tightq demonstrates: with B_Q = S + 2 the recovery is bounded by
	// the summed request budget, k x B_Q bits, and lands far below drain's 11.
	want := map[string]string{"k1": "6.00", "k2": "10.00"}
	for _, scale := range InformedScales {
		scenario, err := InformedScenario("tightq", scale)
		if err != nil {
			t.Fatal(err)
		}
		_, run, err := SimulateInformedRun(scenario)
		if err != nil {
			t.Fatal(err)
		}
		bits := RecoveredBits(run.Lo, run.Hi, scenario.Lo, scenario.Hi)
		if got := fmt.Sprintf("%.2f", bits); got != want[scale] {
			t.Fatalf("tightq/%s recovers %s bits, pinned %s", scale, got, want[scale])
		}
		if bits > float64(int64(scenario.Tasks)*TightQTier.MaxQueries) {
			t.Fatalf("tightq/%s exceeds the summed request budget", scale)
		}
	}
}

// The registered tightq profile Catalog routes to a budget equal to TightQTier.
func TestTightQCatalog(t *testing.T) {
	parsed, err := catalog.Load(filepath.Join("..", "..", "config", "profiles", "adversary-tightq.catalog.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	budget, found := parsed.LookupBudgetProfile(TightQTier.BudgetProfile)
	if !found || budget.MaxReleaseFacts != TightQTier.MaxRelease || budget.MaxInfluenceFacts != TightQTier.MaxDependency ||
		budget.MaxOutcomeFacts != TightQTier.MaxOutcome || budget.MaxQueries != TightQTier.MaxQueries || budget.MaxRows != ResourceRows {
		t.Fatalf("tightq catalog budget %+v disagrees with %+v", budget, TightQTier)
	}
	routed := false
	for _, route := range parsed.ApprovalRoutes {
		routed = routed || (route.BudgetProfile == TightQTier.BudgetProfile && len(route.Products) == 3)
	}
	if !routed {
		t.Fatal("tightq catalog does not route its Product set to the tightq budget")
	}
}
