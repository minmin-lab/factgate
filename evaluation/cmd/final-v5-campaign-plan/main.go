// Command final-v5-campaign-plan derives the per-profile deployment plan for a
// formal campaign replicate.
//
// The formal runner brings one deployment up and runs nine experiments against
// it. That cannot serve the Artifact arm, which verifies that the Gateway
// signing its Receipts was serving the result-heavy profile Catalog, so the
// campaign becomes one deployment per profile. This command says which
// deployments those are, which cells each carries, and which profiles are not
// yet activatable -- it never activates or measures anything.
//
// -shape prints the derived publication campaign shape (deployments, cells per
// segment, fresh executions, records, measured samples) instead of the plan;
// -write-shape/-verify-shape maintain the committed copy the paper macro
// pipeline reads.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"taskbound.local/agent-data-gateway/evaluation/internal/concurrencyfixture"
	"taskbound.local/agent-data-gateway/evaluation/internal/finalv5profile"
)

func main() {
	root := flag.String("root", ".", "repository root")
	registryPath := flag.String("registry", finalv5profile.RegistrySourcePath, "profile registry path")
	preregistrationPath := flag.String("preregistration", concurrencyfixture.PreregistrationSourcePath,
		"source-controlled fixed-N concurrency preregistration")
	requireReady := flag.Bool("require-ready", false,
		"exit non-zero unless every planned deployment is activatable today")
	campaignClass := flag.String("campaign-class", "pilot", "pilot or publication planning semantics")
	shape := flag.Bool("shape", false, "print the derived publication campaign shape instead of the plan")
	writeShape := flag.Bool("write-shape", false, "regenerate the committed publication campaign shape")
	verifyShape := flag.Bool("verify-shape", false, "verify the committed publication campaign shape regenerates byte-for-byte")
	flag.Parse()
	if flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "positional arguments are not accepted")
		os.Exit(2)
	}
	var err error
	switch {
	case *shape || *writeShape || *verifyShape:
		err = runShape(*root, *registryPath, *shape, *writeShape, *verifyShape)
	default:
		err = run(*root, *registryPath, *preregistrationPath, *campaignClass, *requireReady)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func loadRegistry(root, registryPath string) (finalv5profile.Registry, error) {
	payload, err := os.ReadFile(filepath.Join(root, registryPath))
	if err != nil {
		return finalv5profile.Registry{}, fmt.Errorf("read profile registry: %w", err)
	}
	var registry finalv5profile.Registry
	if err := json.Unmarshal(payload, &registry); err != nil {
		return finalv5profile.Registry{}, fmt.Errorf("decode profile registry: %w", err)
	}
	return registry, nil
}

func encodeShape(shape finalv5profile.PublicationShape) ([]byte, error) {
	encoded, err := json.MarshalIndent(shape, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(encoded, '\n'), nil
}

func runShape(root, registryPath string, print, write, verify bool) error {
	if btoi(print)+btoi(write)+btoi(verify) != 1 {
		return errors.New("-shape, -write-shape and -verify-shape are mutually exclusive")
	}
	registry, err := loadRegistry(root, registryPath)
	if err != nil {
		return err
	}
	inputs, err := finalv5profile.LoadPublicationInputs(root, registry)
	if err != nil {
		return err
	}
	encoded, err := encodeShape(inputs.Shape)
	if err != nil {
		return err
	}
	target := filepath.Join(root, finalv5profile.PublicationShapeSourcePath)
	switch {
	case print:
		_, err = os.Stdout.Write(encoded)
		return err
	case write:
		return os.WriteFile(target, encoded, 0o644)
	default:
		committed, err := os.ReadFile(target)
		if err != nil {
			return fmt.Errorf("read committed publication shape: %w", err)
		}
		if !bytes.Equal(committed, encoded) {
			return fmt.Errorf("%s is stale; regenerate it with final-v5-campaign-plan -write-shape",
				finalv5profile.PublicationShapeSourcePath)
		}
		fmt.Printf("publication campaign shape: pass release=%s deployments=%d records=%d profile_cells=%d non_profile_cells=%d total_cells=%d measured_samples=%d\n",
			inputs.Shape.ContractRelease, inputs.Shape.ProfileDeployments, inputs.Shape.DeploymentRecords,
			inputs.Shape.ProfileCells, inputs.Shape.NonProfileCells, inputs.Shape.TotalCells, inputs.Shape.MeasuredSamples)
		return nil
	}
}

func btoi(value bool) int {
	if value {
		return 1
	}
	return 0
}

func run(root, registryPath, preregistrationPath, campaignClass string, requireReady bool) error {
	if campaignClass != "pilot" && campaignClass != "publication" {
		return errors.New("campaign class must be pilot or publication")
	}
	registry, err := loadRegistry(root, registryPath)
	if err != nil {
		return err
	}
	// Pilot planning retains the full registry profile matrix, including
	// source-controlled extension experiments. Formal publication planning is
	// scoped to the frozen protocol's cells (extension profiles are excluded
	// before the denominator closes) and adds the deployment-free cells the
	// protocol assigns to its deployment-free segments.
	var required []string
	var nonProfile map[string]bool
	var nonProfileCampaigns []finalv5profile.PlannedNonProfileCampaign
	if campaignClass == "pilot" {
		for _, profile := range registry.Profiles {
			required = append(required, profile.Cells...)
		}
	} else {
		inputs, err := finalv5profile.LoadPublicationInputs(root, registry)
		if err != nil {
			return err
		}
		registry = inputs.Registry
		required, nonProfile, nonProfileCampaigns = inputs.Required, inputs.NonProfile, inputs.NonProfileCampaigns
	}
	plan, err := finalv5profile.BuildCampaignPlan(registry, required, nonProfile)
	if err != nil {
		return err
	}
	plan.NonProfileCampaigns = nonProfileCampaigns
	if campaignClass == "pilot" {
		preregistration, preregistrationSHA256, err := concurrencyfixture.LoadPreregistration(
			filepath.Join(root, preregistrationPath))
		if err != nil {
			return fmt.Errorf("load concurrency preregistration: %w", err)
		}
		if err := plan.AttachPreregistration(preregistration, preregistrationSHA256); err != nil {
			return err
		}
	}
	encoded, err := json.MarshalIndent(plan, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(encoded))
	if requireReady && plan.ReadyDeployments() != len(plan.Deployments) {
		return errors.New("the campaign plan contains deployments that are not activatable yet")
	}
	return nil
}
