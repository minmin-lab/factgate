package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"testing"

	"taskbound.local/agent-data-gateway/evaluation/internal/finalv5profile"
)

// The publication plan closes the denominators the frozen protocol derives:
// every protocol cell is carried by exactly one deployment or one
// deployment-free segment, and nothing else is.
func TestPublicationPlanClosesProfileAndNonProfileDenominators(t *testing.T) {
	root := filepath.Clean("../../..")
	registry, err := loadRegistry(root, finalv5profile.RegistrySourcePath)
	if err != nil {
		t.Fatal(err)
	}
	inputs, err := finalv5profile.LoadPublicationInputs(root, registry)
	if err != nil {
		t.Fatal(err)
	}
	for _, deployment := range inputs.Registry.Profiles {
		for _, experiment := range deployment.Experiments {
			if !inputs.ProtocolExperiments[experiment] {
				t.Fatalf("publication registry retains extension experiment %q", experiment)
			}
		}
	}
	plan, err := finalv5profile.BuildCampaignPlan(inputs.Registry, inputs.Required, inputs.NonProfile)
	if err != nil {
		t.Fatal(err)
	}
	plan.NonProfileCampaigns = inputs.NonProfileCampaigns
	shape := inputs.Shape
	profileCells := 0
	for _, deployment := range plan.Deployments {
		profileCells += len(deployment.Cells)
	}
	if len(plan.Deployments) != shape.ProfileDeployments || profileCells != shape.ProfileCells ||
		len(plan.NonProfileCells) != shape.NonProfileCells ||
		profileCells+len(plan.NonProfileCells) != shape.TotalCells {
		t.Fatalf("publication plan deployments/profile/non-profile = %d/%d/%d, shape %d/%d/%d",
			len(plan.Deployments), profileCells, len(plan.NonProfileCells),
			shape.ProfileDeployments, shape.ProfileCells, shape.NonProfileCells)
	}
	for _, group := range plan.NonProfileCampaigns {
		expected, ok := shape.Segment(group.ID)
		if !ok || len(group.Cells) != expected.Cells || group.FreshExecutions != expected.Executions(shape.FreshExecutions) ||
			group.ProcessReplicates != expected.ProcessReplicates || group.WarmupsPerCell != expected.WarmupsPerCell ||
			group.MeasuredSamplesPerCell != expected.MeasuredSamplesPerCell || group.ExecutionModel != "deployment_free_process" ||
			group.ProfileBinding != "forbidden" || group.StateInheritance {
			t.Fatalf("non-profile group differs from frozen execution model: %+v", group)
		}
	}
}

// The committed shape the paper pipeline reads must be the derivation of the
// current tree.
func TestCommittedPublicationShapeIsCurrent(t *testing.T) {
	if err := runShape(filepath.Clean("../../.."), finalv5profile.RegistrySourcePath, false, false, true); err != nil {
		t.Fatal(err)
	}
}

// The frozen v1.13 inputs (finalv5profile testdata) still plan the exact bytes
// of the sealed formal-v113-publication-05 campaign-plan.json.
func TestV113InputsPlanTheSealedV113PlanBytes(t *testing.T) {
	root := filepath.Join("..", "..", "internal", "finalv5profile", "testdata", "publication-shape-v113")
	registry, err := loadRegistry(root, finalv5profile.RegistrySourcePath)
	if err != nil {
		t.Fatal(err)
	}
	inputs, err := finalv5profile.LoadPublicationInputs(root, registry)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := finalv5profile.BuildCampaignPlan(inputs.Registry, inputs.Required, inputs.NonProfile)
	if err != nil {
		t.Fatal(err)
	}
	plan.NonProfileCampaigns = inputs.NonProfileCampaigns
	encoded, err := json.MarshalIndent(plan, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(append(encoded, '\n'))
	if got := hex.EncodeToString(digest[:]); got != "29b070cddd75cdaecbb75205b68c702e801ec9bc7a1923a769d538a42d68c9fd" {
		t.Fatalf("v1.13 plan sha256 = %s", got)
	}
}
