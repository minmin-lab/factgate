//go:build mutationprobe

// This file is not compiled in the repository. The mutation driver copies it
// into evaluation/exposure of a scratch tree and runs it with
// -tags mutationprobe, so that the RQ1, RQ2 and RQ3 parts of the exposure
// evaluation are reported separately instead of through the single Run()
// call, which stops at the first failing research question. Each probe
// applies exactly the acceptance condition that Run() and
// TestExposureEvaluationCorpus apply to that research question; none adds
// or removes a check.

package exposureeval

import (
	"testing"

	"taskbound.local/agent-data-gateway/evaluation/exposureoracle"
)

// TestMutationProbeRQ1 is the RQ1 loop of Run(): 24 corpus cases, production
// Release/Dependency FactSets against the independent exposureoracle.
func TestMutationProbeRQ1(t *testing.T) {
	fixtures, err := loadCorpus()
	if err != nil {
		t.Fatal(err)
	}
	relations, err := buildRelations(fixtures.Relations)
	if err != nil {
		t.Fatalf("build relations: %v", err)
	}
	cases := 0
	for _, testCase := range fixtures.GroundTruth {
		observation, _, err := evaluateOperation(fixtures.ProfileVersion, relations, testCase.Operation)
		if err != nil {
			t.Errorf("ground truth %s: production error: %v", testCase.ID, err)
			continue
		}
		expected, err := exposureoracle.Evaluate(corpusJSON, testCase.Operation)
		if err != nil {
			t.Fatalf("independent ground truth %s: %v", testCase.ID, err)
		}
		actualRelease, err := oracleFactSet(observation.Release)
		if err != nil {
			t.Errorf("ground truth %s release hash: %v", testCase.ID, err)
			continue
		}
		actualInfluence, err := oracleFactSet(observation.Influence)
		if err != nil {
			t.Errorf("ground truth %s influence hash: %v", testCase.ID, err)
			continue
		}
		if !sameOracleSet(actualRelease, expected.Release) || !sameOracleSet(actualInfluence, expected.Influence) {
			t.Errorf("ground truth %s differs from independent oracle: release=%d/%d influence=%d/%d",
				testCase.ID, len(actualRelease), len(expected.Release), len(actualInfluence), len(expected.Influence))
			continue
		}
		cases++
	}
	if cases != 24 {
		t.Errorf("RQ1 passed %d of 24 cases", cases)
	}
}

// TestMutationProbeRQ2 is the shared-implementation RQ2 preflight of Run()
// (selection/projection commutation and page partitions) together with the
// closed-language rewrite/charge-invariance stream (RQ2Exposure). The
// PostgreSQL RQ2 campaign (postgresoracle) imports no production code and is
// therefore not a mutation detector.
func TestMutationProbeRQ2(t *testing.T) {
	fixtures, err := loadCorpus()
	if err != nil {
		t.Fatal(err)
	}
	relations, err := buildRelations(fixtures.Relations)
	if err != nil {
		t.Fatalf("build relations: %v", err)
	}
	summary, err := runRewriteTrials(fixtures.ProfileVersion, relations["expenses"])
	if err != nil {
		t.Errorf("RQ2 preflight error: %v", err)
	} else if summary.GeneratedAttempts != 16 || summary.Mismatches != 0 {
		t.Errorf("RQ2 preflight attempts=%d mismatches=%d", summary.GeneratedAttempts, summary.Mismatches)
	}
	invariance, err := RunExposureRewriteInvariance()
	if err != nil {
		t.Errorf("RQ2 rewrite invariance error: %v", err)
		return
	}
	if invariance.Mismatches != 0 {
		t.Errorf("RQ2 rewrite invariance mismatches=%d", invariance.Mismatches)
	}
	for _, result := range invariance.Results {
		nfOK := !result.NormalFormRequired || result.NormalFormEqual
		if !nfOK || !result.ReleaseEqual || !result.InfluenceEqual || !result.ChargeDeltaZero {
			t.Errorf("rewrite %s on %s not invariant: %+v", result.Case, result.Dataset, result)
		}
	}
}

// TestMutationProbeRQ3 is the deterministic RQ3 part of Run(): join
// multiplicity, split/merge, overlapping pagination, cache retry, snapshot
// update, and the outcome-probing campaign. The five PostgreSQL integration
// tests of RQ3 are run by the driver as a separate suite.
func TestMutationProbeRQ3(t *testing.T) {
	fixtures, err := loadCorpus()
	if err != nil {
		t.Fatal(err)
	}
	relations, err := buildRelations(fixtures.Relations)
	if err != nil {
		t.Fatalf("build relations: %v", err)
	}
	summary, err := runAdversarial(fixtures, relations)
	if err != nil {
		t.Fatalf("RQ3: %v", err)
	}
	if summary.DeterministicPassed != summary.DeterministicCases ||
		summary.DeterministicCases+len(summary.IntegrationManifest) != summary.Cases ||
		!summary.OutcomeProbing.Passed || summary.OutcomeProbing.DistinctOutcomeFacts != 3 ||
		summary.OutcomeProbing.NovelOutcomeCharges != 3 || summary.OutcomeProbing.ReplayOutcomeCharge != 0 ||
		summary.OutcomeProbing.EquivalentRewriteCharge != 0 {
		t.Fatalf("RQ3 summary rejected: %+v", summary)
	}
}
