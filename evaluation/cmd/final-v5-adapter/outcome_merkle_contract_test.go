package main

import (
	"context"
	"os"
	"strings"
	"testing"

	"taskbound.local/agent-data-gateway/evaluation/internal/experiment"
	"taskbound.local/agent-data-gateway/evaluation/internal/finalv5binding"
)

// The Outcome-Merkle cell (scale, merkle_control) evaluates the production
// radix structure against a Control store, so this test needs the segment's
// backend: a fresh PostgreSQL initialized by final-v5-control-init, named by
// TASKGATE_FINAL_V5_CONTROL_DSN. The cell reads exactly one thing from the
// private Dataset Binding, its enable_outcome_merkle gate. With
// TASKGATE_DATASET_BINDINGS and the two pre-start SHA pins set, the real
// binding is loaded and checked as the launchers check it; otherwise a fixture
// section carrying only that gate stands in, and the test says so.
func TestOutcomeMerkleSamplesPassTheRunner(t *testing.T) {
	if os.Getenv("TASKGATE_FINAL_V5_CONTROL_DSN") == "" {
		t.Skip("TASKGATE_FINAL_V5_CONTROL_DSN (a control-init database) is required")
	}
	root := repositoryRoot(t)
	t.Chdir(root)
	if os.Getenv("TASKGATE_DATASET_BINDINGS") == "" {
		t.Log("no private Dataset Binding on this host: the enable_outcome_merkle gate is a fixture")
		original := outcomeMerkleBinding
		outcomeMerkleBinding = func() (adapterDeploymentBinding, error) {
			return adapterDeploymentBinding{Section: adapterBindingSection{
				Scale: &finalv5binding.ScaleBinding{EnableOutcomeMerkle: true}}}, nil
		}
		t.Cleanup(func() { outcomeMerkleBinding = original })
	}
	// The launchers hand this segment only the outcome-merkle cells. Keep the
	// 10k-root cells that cover full, partial, and zero block reuse (the last
	// is the geometry the P64b round rejected) so one run stays short.
	keep := map[string]bool{"10k-x1-o0": true, "10k-x1-o100": true, "10k-x100-o50": true, "10k-x10k-o0": true}
	config := shrinkConfig(launcherConfig(t, root, "scale.example.json", "scale"),
		func(scale string) bool { return keep[scale] })
	if len(config.Workloads) != 1 || config.Workloads[0].ID != "outcome-merkle" ||
		len(config.Workloads[0].Scales) != len(keep) {
		t.Fatalf("the Outcome-Merkle cells are not the ones selected: %+v", config.Workloads)
	}
	adapter, err := newScaleAdapter(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer adapter.Close()
	var statuses []string
	err = experiment.ValidateSegmentSamples(config, "deployment-01", func(operation experiment.AdapterOperation) experiment.Sample {
		sample := adapter.Execute(context.Background(), operation)
		statuses = append(statuses, operation.Scale+":"+sample.Status+"/"+sample.ErrorCode)
		return sample
	})
	if err != nil {
		t.Fatalf("the runner rejects Outcome-Merkle samples: %v (adapter: %v)", err, statuses)
	}
	for _, status := range statuses {
		if !strings.Contains(status, ":pass/") {
			t.Fatalf("Outcome-Merkle adapter samples: %v", statuses)
		}
	}
}
