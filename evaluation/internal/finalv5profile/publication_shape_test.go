package finalv5profile

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// testdata/publication-shape-v113 is a byte copy of the frozen v1.13 protocol,
// workload manifest, Contract Index, profile registry and RQ5 coordinate map
// (the inputs of sealed campaign formal-v113-publication-05). Before the
// campaign shape was derived, the planner, the dry gate, the split finalizer,
// the launcher and the seal script each carried these numbers as literals;
// the derivation must reproduce every one of them exactly.
const v113ShapeRoot = "testdata/publication-shape-v113"

func TestPublicationShapeOfV113EqualsTheFormerLiterals(t *testing.T) {
	registry, _, err := LoadRegistry(v113ShapeRoot)
	if err != nil {
		t.Fatal(err)
	}
	inputs, err := LoadPublicationInputs(v113ShapeRoot, registry)
	if err != nil {
		t.Fatal(err)
	}
	shape := inputs.Shape
	type literal struct {
		name      string
		got, want int
	}
	for _, value := range []literal{
		{"total cells (campaign-plan main.go:83, split 198, runner 1441, seal 33)", shape.TotalCells, 172},
		{"profile cells (split 68/198/246, runner 1440, seal 30)", shape.ProfileCells, 125},
		{"profile deployments (split 68)", shape.ProfileDeployments, 11},
		{"deployment records (split 246, seal 40)", shape.DeploymentRecords, 33},
		{"deployment-free cells (campaign-plan main.go:236, split 106)", shape.NonProfileCells, 47},
		{"scale deployment-free cells (split 78/106/198, runner 1440, seal 31)", shape.NonProfileCellsByExperiment["scale"], 36},
		{"compiler deployment-free cells (split 79/106/198, runner 1441, seal 32)", shape.NonProfileCellsByExperiment["compiler"], 11},
		{"deployment-free segments (campaign-plan main.go:236, split 106)", len(shape.DeploymentFreeSegments), 2},
		{"fresh executions (campaign-plan 172/220, split 83/179/195/210/396/654, runner 34/1361, seal 34)", shape.FreshExecutions, 3},
		{"deployment-free executions (seal 61)", shape.DeploymentFreeExecutions, 6},
		{"profile measured samples (ledger P92-V111-FORMAL-03)", shape.ProfileMeasuredSamples, 9393},
		{"deployment-free measured samples (compiler 16500 + scale 3240)", shape.NonProfileMeasuredSamples, 19740},
	} {
		if value.got != value.want {
			t.Errorf("%s = %d, want %d", value.name, value.got, value.want)
		}
	}
	if len(inputs.Required) != 172 || len(inputs.NonProfile) != 47 || len(inputs.NonProfileCampaigns) != 2 {
		t.Fatalf("required/non-profile/groups = %d/%d/%d, want 172/47/2",
			len(inputs.Required), len(inputs.NonProfile), len(inputs.NonProfileCampaigns))
	}
	want := map[string][4]int{ // cells, processes, warmups, samples
		"scale-outcome-merkle": {36, 1, 5, 30},
		"compiler":             {11, 5, 1, 100},
	}
	for _, group := range inputs.NonProfileCampaigns {
		expected, ok := want[group.ID]
		if !ok || len(group.Cells) != expected[0] || group.ProcessReplicates != expected[1] ||
			group.WarmupsPerCell != expected[2] || group.MeasuredSamplesPerCell != expected[3] ||
			group.FreshExecutions != 3 {
			t.Fatalf("segment %s differs from the former literal: %+v", group.ID, group)
		}
	}
	if shape.ContractRelease != "final-v5-contracts-v1.13" {
		t.Fatalf("release = %q", shape.ContractRelease)
	}
	samples := map[string]int{}
	for _, experiment := range shape.Experiments {
		samples[experiment.ExperimentID] += experiment.MeasuredSamples
	}
	// The sealed v1.13 bucket counts (ledger P10-R2-LOOP-21) plus the two
	// deployment-free segments.
	for experiment, count := range map[string]int{"baseline": 5220, "scale": 2160 + 3240, "provsql": 810,
		"artifact": 540, "concurrency": 450, "attack": 135, "rls": 54, "rq5": 24, "compiler": 16500} {
		if samples[experiment] != count {
			t.Errorf("%s measured samples = %d, want %d", experiment, samples[experiment], count)
		}
	}
	encoded, err := json.MarshalIndent(shape, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	expected, err := os.ReadFile(filepath.Join(v113ShapeRoot, "expected-shape.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(append(encoded, '\n'), expected) {
		t.Fatal("v1.13 shape differs from testdata expected-shape.json")
	}
}

func TestPublicationShapeRejectsUncoveredAndAmbiguousCells(t *testing.T) {
	registry, _, err := LoadRegistry(v113ShapeRoot)
	if err != nil {
		t.Fatal(err)
	}
	dropped := registry
	dropped.Profiles = nil
	for _, profile := range registry.Profiles {
		if profile.Alias != "rls-bounded" {
			dropped.Profiles = append(dropped.Profiles, profile)
		}
	}
	if _, err := LoadPublicationInputs(v113ShapeRoot, dropped); err == nil {
		t.Fatal("a protocol cell carried by no profile was accepted")
	}
	// A profile carrying protocol cells and a pilot-only experiment deploys
	// for its protocol cells only.
	mixed := registry
	mixed.Profiles = append([]Profile(nil), registry.Profiles...)
	for index := range mixed.Profiles {
		if mixed.Profiles[index].Alias == "rls-bounded" {
			mixed.Profiles[index].Cells = append(append([]string(nil), mixed.Profiles[index].Cells...),
				"counter/counter-comparator-v1/natural/release")
			mixed.Profiles[index].Experiments = append(append([]string(nil), mixed.Profiles[index].Experiments...), "counter")
		}
	}
	inputs, err := LoadPublicationInputs(v113ShapeRoot, mixed)
	if err != nil {
		t.Fatalf("a profile with a pilot-only experiment was refused: %v", err)
	}
	for _, deployment := range inputs.Shape.Deployments {
		if deployment.Alias == "rls-bounded" && (deployment.PilotOnlyCells != 1 || deployment.Cells != 2 ||
			len(deployment.Experiments) != 1 || deployment.Experiments[0] != "rls") {
			t.Fatalf("pilot-only cells leaked into the publication deployment: %+v", deployment)
		}
	}
	if inputs.Shape.TotalCells != 172 {
		t.Fatalf("pilot-only cell changed the denominator to %d", inputs.Shape.TotalCells)
	}
	// An experiment split across the protocol boundary on one profile is
	// ambiguous and refused.
	split := registry
	split.Profiles = append([]Profile(nil), registry.Profiles...)
	for index := range split.Profiles {
		if split.Profiles[index].Alias == "rls-bounded" {
			split.Profiles[index].Cells = append(append([]string(nil), split.Profiles[index].Cells...),
				"rls/adaptive-100-v1/100-queries/not-preregistered")
		}
	}
	if _, err := LoadPublicationInputs(v113ShapeRoot, split); err == nil {
		t.Fatal("a profile splitting one experiment across the protocol boundary was accepted")
	}
	stale := registry
	stale.ContractRelease = "final-v5-contracts-v1.12"
	if _, err := LoadPublicationInputs(v113ShapeRoot, stale); err == nil {
		t.Fatal("a registry naming another contract release was accepted")
	}
}
