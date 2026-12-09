package experiment

import (
	"testing"

	"taskbound.local/agent-data-gateway/evaluation/finalv5counter"
)

// A legit-task sample that realizes the a-priori table passes the counter
// gate; one that admits a statement the table refuses does not.
func legitCounterSample(t *testing.T, arm string) Sample {
	t.Helper()
	manifest, err := finalv5counter.LoadLegit()
	if err != nil {
		t.Fatal(err)
	}
	trace, err := manifest.Trace(arm)
	if err != nil {
		t.Fatal(err)
	}
	evidence := &CounterVerificationEvidence{Version: CounterEvidenceVersion, CorpusID: finalv5counter.LegitCorpusID,
		CorpusSHA256: finalv5counter.LegitCorpusSHA256(), Arm: arm, Ordering: finalv5counter.LegitScale,
		BudgetProfile: finalv5counter.ArmProfiles[arm]}
	root := RootLedgerSnapshot{}
	for _, step := range trace.Steps {
		before := root
		record := CounterStepEvidence{Position: step.Position, SourceIndex: step.SourceIndex, StepID: step.StepID,
			ClientMS: 1, Before: &before}
		if step.Accepted {
			root.ReleaseCardinality += step.NovelRelease
			root.DependencyCardinality += step.NovelDep
			root.OutcomeCardinality += step.NovelOutcome
			record.Accepted, record.ReleasedRows = true, step.ReleasedRows
			record.ChargedReleaseFacts, record.ChargedDependencyFacts, record.ChargedOutcomeFacts =
				step.NovelRelease, step.NovelDep, step.NovelOutcome
			evidence.AcceptedSteps++
		} else {
			record.Rejected, record.ObservedErrorCode = true, "EXPOSURE_BUDGET_EXHAUSTED"
			evidence.RefusedSteps++
			if evidence.FirstRefusal == 0 {
				evidence.FirstRefusal = step.Position
			}
		}
		after := root
		record.After = &after
		evidence.Steps = append(evidence.Steps, record)
	}
	final := root
	evidence.FinalRoot = &final
	return Sample{ExperimentID: "counter", WorkloadID: finalv5counter.LegitWorkloadID, Scale: finalv5counter.LegitScale,
		Mode: arm, System: "taskgate", Status: "pass", CounterVerification: evidence}
}

func TestCounterGateAcceptsLegitTaskTables(t *testing.T) {
	for _, arm := range finalv5counter.LegitArms {
		if err := ValidateCounterEvidence(legitCounterSample(t, arm)); err != nil {
			t.Fatalf("%s: %v", arm, err)
		}
	}
	sample := legitCounterSample(t, "exact")
	for index := range sample.CounterVerification.Steps {
		step := &sample.CounterVerification.Steps[index]
		if step.Rejected {
			step.Rejected, step.Accepted, step.ObservedErrorCode = false, true, ""
			break
		}
	}
	if err := ValidateCounterEvidence(sample); err == nil {
		t.Fatal("an exact-arm legit sample that admitted a refused statement passed")
	}
	sample = legitCounterSample(t, "rows")
	sample.CounterVerification.CorpusID = finalv5counter.CorpusID
	if err := ValidateCounterEvidence(sample); err == nil {
		t.Fatal("a legit sample bound to the comparator corpus passed")
	}
}
