package experiment

import "testing"

// A publication-class naiveledger, grain, martload or mutation sample has no
// per-sample TaskGate root and no Gateway Receipt/AVAILABLE artifact. The
// runner already exempts these segments from the fresh-root rule; before this
// the finalizer did not, so the real np-reh-01 naiveledger records, rewritten
// to the publication form the formal launcher writes, were refused with
// "missing or reused fresh TaskGate root hash" and "TaskGate pass sample lacks
// verified current Receipt/AVAILABLE evidence" -- the sealed campaign would
// have failed at its last step. Profile experiments keep both checks.
func TestFinalizerExemptsToolManagedSegmentsLikeTheRunner(t *testing.T) {
	for _, experimentID := range []string{"naiveledger", "grain", "martload", "mutation"} {
		sample := Sample{ExperimentID: experimentID, System: "taskgate", Mode: "paired", Status: "pass"}
		if !toolManagedRoots(experimentID) {
			t.Fatalf("%s is not tool-managed in the runner", experimentID)
		}
		if finalizerChecksTaskGateRoot(sample) || requiresArtifactEvidence(sample) {
			t.Fatalf("%s is still held to Gateway root/Receipt evidence by the finalizer", experimentID)
		}
	}
	for _, experimentID := range []string{"baseline", "attack", "adversary", "throughput", "concurrency"} {
		sample := Sample{ExperimentID: experimentID, System: "taskgate", Mode: "direct", Status: "pass"}
		if !finalizerChecksTaskGateRoot(sample) || !requiresArtifactEvidence(sample) {
			t.Fatalf("profile experiment %s lost its Gateway root/Receipt checks", experimentID)
		}
	}
	if finalizerChecksTaskGateRoot(Sample{ExperimentID: "baseline", System: "postgresql"}) {
		t.Fatal("a PostgreSQL arm is held to a TaskGate root")
	}
}
