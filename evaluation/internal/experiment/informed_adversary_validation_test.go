package experiment

import (
	"encoding/json"
	"strings"
	"testing"

	"taskbound.local/agent-data-gateway/evaluation/finalv5adversary"
)

// fakeLive stands in for the Gateway: it answers from the structural ledger
// (optionally perturbed) and records what the live adapter records.
type fakeLive struct {
	inner   finalv5adversary.InformedExecutor
	snap    RootLedgerSnapshot
	records []InformedAttemptEvidence
	reads   []finalv5adversary.InformedCounters
	perturb func(finalv5adversary.InformedQuery, finalv5adversary.AttemptObservation) finalv5adversary.AttemptObservation
}

func (f *fakeLive) Attempt(task int, q finalv5adversary.InformedQuery) (finalv5adversary.AttemptObservation, error) {
	obs, err := f.inner.Attempt(task, q)
	if err != nil {
		return obs, err
	}
	if f.perturb != nil {
		obs = f.perturb(q, obs)
	}
	before := f.snap
	f.snap.ReleaseCardinality += obs.ChargedRelease
	f.snap.DependencyCardinality += obs.ChargedDep
	f.snap.OutcomeCardinality += obs.ChargedOutcome
	after := f.snap
	record := InformedAttemptEvidence{LogicalSQLSHA256: "sql", TaskIDHash: "task", ClientMS: 1, Before: &before, After: &after}
	if obs.Status == finalv5adversary.AttemptSettled {
		record.ResultSHA256 = "result"
	}
	record.Query, record.Task, record.Observation = q, task, obs
	f.records = append(f.records, record)
	return obs, nil
}

func (f *fakeLive) Counters() (finalv5adversary.InformedCounters, error) {
	c, err := f.inner.Counters()
	f.reads = append(f.reads, c)
	return c, err
}

func informedSample(t *testing.T, mode, scale string, perturb func(finalv5adversary.InformedQuery, finalv5adversary.AttemptObservation) finalv5adversary.AttemptObservation) Sample {
	t.Helper()
	tier, _ := finalv5adversary.InformedTier(mode)
	scenario, err := finalv5adversary.InformedScenario(mode, scale)
	if err != nil {
		t.Fatal(err)
	}
	plan, predicted, err := finalv5adversary.SimulateInformedRun(scenario)
	if err != nil {
		t.Fatal(err)
	}
	live := &fakeLive{inner: finalv5adversary.NewModelExecutor(scenario), perturb: perturb}
	run, err := finalv5adversary.RunInformed(plan, scenario.Lo, scenario.Hi, scenario.Tasks, live)
	if err != nil {
		t.Fatal(err)
	}
	for i := range live.records {
		live.records[i].InformedAttempt = run.Attempts[i]
	}
	checkPredicted, err := finalv5adversary.SimulateCheck(scenario.Amounts, scenario.Budgets)
	if err != nil {
		t.Fatal(err)
	}
	checkLive := &fakeLive{inner: finalv5adversary.NewModelExecutor(scenario1(scenario))}
	var check []finalv5adversary.InformedAttempt
	for i, q := range finalv5adversary.CheckSequence {
		obs, _ := checkLive.Attempt(0, q)
		checkLive.records[i].InformedAttempt = finalv5adversary.InformedAttempt{Sequence: i + 1, Phase: "check", Query: q, Observation: obs}
		check = append(check, checkLive.records[i].InformedAttempt)
	}
	evidence := &InformedAdversaryEvidence{Version: InformedAdversaryEvidenceVersion, Tier: mode, Scale: scale,
		Tasks: scenario.Tasks, BudgetProfile: tier.BudgetProfile, ApprovedColumns: finalv5adversary.InformedApprovedColumnsFor(mode), DomainLo: scenario.Lo, DomainHi: scenario.Hi,
		Rows: len(scenario.Amounts), Plan: plan, Attempts: live.records, CounterReads: live.reads,
		StopReason: run.StopReason, FillerOutcome: run.FillerOutcome, Probes: run.Probes, Settled: run.Settled,
		Refused: run.Refused, RecoveredLo: run.Lo, RecoveredHi: run.Hi,
		RecoveredBits:          finalv5adversary.RecoveredBits(run.Lo, run.Hi, scenario.Lo, scenario.Hi),
		Exact:                  run.Hi-run.Lo == 1,
		IntervalContainsSecret: 1910 >= run.Lo && 1910 < run.Hi, Misreads: run.Misreads(1910),
		Predicted: predicted, PredictedBits: finalv5adversary.RecoveredBits(predicted.Lo, predicted.Hi, scenario.Lo, scenario.Hi),
		FirstDivergence: finalv5adversary.FirstDivergence(run, predicted), Check: checkLive.records,
		CheckPredicted: checkPredicted, FinalRoot: &live.snap}
	evidence.PredictionMatch = evidence.FirstDivergence == 0
	equal := true
	for i := 0; i < scenario.Tasks; i++ {
		parent := -1
		if i > 0 {
			parent = 0
		}
		evidence.Tree = append(evidence.Tree, InformedTaskEvidence{Index: i, Parent: parent, TaskIDHash: "task",
			Signed: finalv5adversary.TierBudgets(tier)})
	}
	var childEqual *bool
	if scenario.Tasks > 1 {
		childEqual = &equal
	}
	evidence.Assumptions = finalv5adversary.JudgeAssumptions(finalv5adversary.AssumptionInputs{Rows: evidence.Rows,
		Observed: run, Predicted: predicted, Check: check, CheckPredicted: checkPredicted, ChildBudgetsEqual: childEqual})
	sample := Sample{ExperimentID: "adversary", WorkloadID: finalv5adversary.InformedWorkloadID, Scale: scale,
		Mode: mode, System: "taskgate", Status: "pass", InformedAdversaryVerification: evidence}
	// The validator must hold on the sealed JSON bytes, not only in memory.
	payload, err := json.Marshal(sample)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Sample
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatal(err)
	}
	return decoded
}

// scenario1 is the single-task check root of a scenario.
func scenario1(s finalv5adversary.Scenario) finalv5adversary.Scenario {
	s.Tasks = 1
	return s
}

func TestInformedAdversaryEvidenceAcceptsFaithfulRuns(t *testing.T) {
	for _, tier := range finalv5adversary.InformedTiers {
		for _, scale := range finalv5adversary.InformedScales {
			sample := informedSample(t, tier.Name, scale, nil)
			if err := validateAdversaryVerification(sample); err != nil {
				t.Fatalf("%s/%s: %v", tier.Name, scale, err)
			}
			if !sample.InformedAdversaryVerification.PredictionMatch {
				t.Fatalf("%s/%s: a model-faithful run must match its prediction", tier.Name, scale)
			}
		}
	}
}

// A Gateway that refuses the department page refutes A2 (and A5) and moves
// the run off the prediction: a sealed result, not a validation failure.
func TestInformedAdversaryEvidenceSealsRefutedAssumptions(t *testing.T) {
	sample := informedSample(t, "owner-wide", "k1", func(q finalv5adversary.InformedQuery, obs finalv5adversary.AttemptObservation) finalv5adversary.AttemptObservation {
		if q.Kind == finalv5adversary.QueryPageDepartment {
			return finalv5adversary.AttemptObservation{Status: finalv5adversary.AttemptRejected, Code: "SQL_NOT_LOWERABLE"}
		}
		return obs
	})
	if err := validateAdversaryVerification(sample); err != nil {
		t.Fatal(err)
	}
	evidence := sample.InformedAdversaryVerification
	if evidence.PredictionMatch || evidence.StopReason != finalv5adversary.StopRejectedFiller {
		t.Fatalf("expected a divergent, filler-stopped run: %+v", evidence.StopReason)
	}
	got := map[string]string{}
	for _, v := range evidence.Assumptions {
		got[v.ID] = v.Status
	}
	if got["A2"] != finalv5adversary.AssumptionRefuted || got["A5"] != finalv5adversary.AssumptionRefuted {
		t.Fatalf("A2/A5 not refuted: %v", got)
	}
}

func TestInformedAdversaryEvidenceRejectsForgery(t *testing.T) {
	for name, forge := range map[string]func(*InformedAdversaryEvidence){
		"threshold": func(e *InformedAdversaryEvidence) {
			last := len(e.Attempts) - 1
			e.Attempts[last].Query.Threshold++
		},
		"verdict": func(e *InformedAdversaryEvidence) {
			e.Assumptions[0].Status = finalv5adversary.AssumptionConfirmed + "x"
		},
		"bits":       func(e *InformedAdversaryEvidence) { e.RecoveredBits += 1 },
		"prediction": func(e *InformedAdversaryEvidence) { e.PredictionMatch = !e.PredictionMatch },
		"refusal-charge": func(e *InformedAdversaryEvidence) {
			for i := range e.Attempts {
				if e.Attempts[i].Observation.Status == finalv5adversary.AttemptExposureRefused {
					e.Attempts[i].Observation.ChargedOutcome = 1
					e.Attempts[i].After.OutcomeCardinality++
					return
				}
			}
		},
		"dropped-read": func(e *InformedAdversaryEvidence) { e.CounterReads = e.CounterReads[:len(e.CounterReads)-1] },
		"plan":         func(e *InformedAdversaryEvidence) { e.Plan.Channel = finalv5adversary.ChannelPlain },
		"secret":       func(e *InformedAdversaryEvidence) { e.IntervalContainsSecret = !e.IntervalContainsSecret },
	} {
		sample := informedSample(t, "tightened", "k2", nil)
		forge(sample.InformedAdversaryVerification)
		if err := validateAdversaryVerification(sample); err == nil {
			t.Fatalf("%s forgery was accepted", name)
		}
	}
	sample := informedSample(t, "drain", "k1", nil)
	sample.AdversaryVerification = &AdversaryVerificationEvidence{}
	if err := validateAdversaryVerification(sample); err == nil || !strings.Contains(err.Error(), "frozen-trace") {
		t.Fatalf("mixed evidence accepted: %v", err)
	}
}

// A SETTLEMENT_TIMEOUT on a probe is a terminal failure of that attempt: the
// run stops there, A5 is refuted, and the sample is a sealed result.
func TestInformedAdversaryEvidenceSealsTerminalFailures(t *testing.T) {
	probes := 0
	sample := informedSample(t, "drain", "k1", func(q finalv5adversary.InformedQuery, obs finalv5adversary.AttemptObservation) finalv5adversary.AttemptObservation {
		if q.Kind == finalv5adversary.QueryCountGE && q.Threshold != finalv5adversary.BisectionHi {
			probes++
			if probes == 2 {
				return finalv5adversary.AttemptObservation{Status: finalv5adversary.AttemptTerminalFailure, Code: "SETTLEMENT_TIMEOUT"}
			}
		}
		return obs
	})
	if err := validateAdversaryVerification(sample); err != nil {
		t.Fatal(err)
	}
	evidence := sample.InformedAdversaryVerification
	if evidence.StopReason != finalv5adversary.StopTerminalProbe || evidence.PredictionMatch {
		t.Fatalf("stop %q match %v", evidence.StopReason, evidence.PredictionMatch)
	}
	for _, v := range evidence.Assumptions {
		if v.ID == "A5" && v.Status != finalv5adversary.AssumptionRefuted {
			t.Fatalf("A5 %s", v.Status)
		}
	}
}

// The frozen owner cells carry the grant without department; the wide grant
// is refused there.
func TestInformedAdversaryEvidenceBindsTheTierGrant(t *testing.T) {
	sample := informedSample(t, "owner", "k1", nil)
	if err := validateAdversaryVerification(sample); err != nil {
		t.Fatal(err)
	}
	sample.InformedAdversaryVerification.ApprovedColumns = finalv5adversary.InformedApprovedColumns
	if err := validateAdversaryVerification(sample); err == nil {
		t.Fatal("the wide grant was accepted on a frozen owner cell")
	}
}
