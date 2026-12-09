package generatedalgebra

import "testing"

func TestGeneratedPlansAgreeWithProduction(t *testing.T) {
	report := Run(20260830, 3, 200)
	if report.Mismatches != 0 || report.HashMismatches != 0 || len(report.Failures) != 0 {
		t.Fatalf("differential campaign failed: %+v", report)
	}
	// The reference follows V5 for the grouped count(*) witness; the retired
	// V2 algebra differs on exactly that identity. The difference is reported,
	// not relaxed: pinned per plan and per fact for this seed.
	if report.CountStarWitnessPlans != 40 || report.CountStarWitnessFacts != 155 {
		t.Fatalf("grouped count(*) witness differences vs V2 = %d plans / %d facts, pinned 40 / 155",
			report.CountStarWitnessPlans, report.CountStarWitnessFacts)
	}
	for _, kind := range []string{"project", "group", "global", "join", "select", "page", "derived", "derived_mixed"} {
		if report.Coverage[kind] == 0 {
			t.Fatalf("no coverage for %s: %+v", kind, report.Coverage)
		}
	}
	if report.Conservation["split_projection_MISMATCH"] != 0 || report.Conservation["page_partition_MISMATCH"] != 0 {
		t.Fatalf("conservation failed: %+v", report.Conservation)
	}
}
