package finalv5counter

import (
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"

	"taskbound.local/agent-data-gateway/evaluation/finalv5rls"
)

// The E2 legitimate-task workload (contract release v1.14): a small, fixed
// set of benign statements serving the owner's granted purpose ("review the
// sales department's receipts": page through them, count and list the large
// ones), run on its own fresh root under every comparator arm, so that
// "legitimate task completion" is a measured column next to the adversarial
// trace's leakage. Statements are built with the finalv5rls constructors the
// adversary corpus already uses (single source of fact encodings), and every
// arm's accept/refuse table is derived a priori by the same greedy set
// simulation as the comparator corpus.
const (
	LegitCorpusID   = "taskgate-final-v5-counter-legit-tasks-corpus-v1"
	LegitWorkloadID = "counter-legit-tasks-v1"
	// LegitScale names the single frozen statement list.
	LegitScale = "legit-12"
)

// LegitArms are the arms the legit workload runs under (the protocol's
// counter arms; the release arm stays pilot-only).
var LegitArms = [3]string{"exact", "rows", "queries"}

// LegitManifest is the frozen legit-task corpus.
type LegitManifest struct {
	SchemaVersion int        `json:"schema_version"`
	CorpusID      string     `json:"corpus_id"`
	WorkloadID    string     `json:"workload_id"`
	Product       string     `json:"product"`
	RLSCorpusID   string     `json:"rls_corpus_id"`
	Statements    []string   `json:"statements"`
	Traces        []ArmTrace `json:"traces"`
}

//go:embed legit-v1.json
var legitBytes []byte

// LegitCorpusSHA256 is the embedded legit corpus digest.
func LegitCorpusSHA256() string {
	digest := sha256.Sum256(legitBytes)
	return hex(digest[:])
}

// LegitSteps is the frozen statement list in execution order.
func LegitSteps(rls finalv5rls.Manifest) ([]finalv5rls.Step, error) {
	var steps []finalv5rls.Step
	add := func(step finalv5rls.Step, err error) error {
		if err != nil {
			return err
		}
		steps = append(steps, step)
		return nil
	}
	for index, build := range []func() (finalv5rls.Step, error){
		func() (finalv5rls.Step, error) { return rls.AdversaryPageStep("legit-page-0", 2, 0) },
		func() (finalv5rls.Step, error) { return rls.AdversaryPageStep("legit-page-2", 2, 2) },
		func() (finalv5rls.Step, error) { return rls.AdversaryPageStep("legit-page-4", 2, 4) },
		func() (finalv5rls.Step, error) { return rls.AdversaryCountProbeStep("legit-count-ge-1000", 1000) },
		func() (finalv5rls.Step, error) { return rls.AdversaryListingStep("legit-list-ge-1000", 1000) },
		func() (finalv5rls.Step, error) { return rls.AdversaryCountProbeStep("legit-count-ge-500", 500) },
		func() (finalv5rls.Step, error) { return rls.AdversaryCountProbeStep("legit-count-ge-1500", 1500) },
		func() (finalv5rls.Step, error) { return rls.AdversaryListingStep("legit-list-ge-1500", 1500) },
		func() (finalv5rls.Step, error) { return rls.AdversaryCountProbeStep("legit-count-all", 0) },
		func() (finalv5rls.Step, error) { return rls.AdversaryPageStep("legit-page-all", 6, 0) },
		func() (finalv5rls.Step, error) { return rls.AdversaryListingStep("legit-list-ge-500", 500) },
		func() (finalv5rls.Step, error) { return rls.AdversaryCountProbeStep("legit-count-ge-2000", 2000) },
	} {
		if err := add(build()); err != nil {
			return nil, fmt.Errorf("legit statement %d: %w", index+1, err)
		}
	}
	return steps, nil
}

// BuildLegitManifest derives the legit corpus by greedy simulation.
func BuildLegitManifest() (LegitManifest, error) {
	rls, err := finalv5rls.Load()
	if err != nil {
		return LegitManifest{}, err
	}
	steps, err := LegitSteps(rls)
	if err != nil {
		return LegitManifest{}, err
	}
	manifest := LegitManifest{SchemaVersion: SchemaVersion, CorpusID: LegitCorpusID, WorkloadID: LegitWorkloadID,
		Product: Product, RLSCorpusID: finalv5rls.CorpusID}
	for _, step := range steps {
		manifest.Statements = append(manifest.Statements, step.LogicalSQL(Product))
	}
	for _, arm := range LegitArms {
		trace, err := simulateArm(arm, LegitScale, naturalOrder(len(steps)), steps)
		if err != nil {
			return LegitManifest{}, err
		}
		manifest.Traces = append(manifest.Traces, trace)
	}
	return manifest, nil
}

// EncodeLegitManifest is the frozen byte encoding.
func EncodeLegitManifest(manifest LegitManifest) ([]byte, error) {
	encoded, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(encoded, '\n'), nil
}

// LoadLegit parses the embedded legit corpus.
func LoadLegit() (LegitManifest, error) {
	var manifest LegitManifest
	if err := json.Unmarshal(legitBytes, &manifest); err != nil {
		return LegitManifest{}, fmt.Errorf("decode embedded legit corpus: %w", err)
	}
	if manifest.SchemaVersion != SchemaVersion || manifest.CorpusID != LegitCorpusID ||
		manifest.WorkloadID != LegitWorkloadID || manifest.Product != Product ||
		manifest.RLSCorpusID != finalv5rls.CorpusID || len(manifest.Traces) != len(LegitArms) {
		return LegitManifest{}, fmt.Errorf("embedded legit corpus disagrees with the frozen constants")
	}
	return manifest, nil
}

// Trace returns one arm's legit table.
func (manifest LegitManifest) Trace(arm string) (ArmTrace, error) {
	for _, trace := range manifest.Traces {
		if trace.Arm == arm {
			return trace, nil
		}
	}
	return ArmTrace{}, fmt.Errorf("legit corpus lacks arm %s", arm)
}
