package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

// Fixtures are the retained E5 pilot records (review-2026-12/
// e5-mart-workload-raw/pilot), split per cell; budget statement details are
// trimmed to the fields the gate reads.
func martloadSample(t *testing.T, file, workload, scale, mode string) Sample {
	t.Helper()
	record, err := os.ReadFile(filepath.Join("testdata", "martload-pilot", file))
	if err != nil {
		t.Fatal(err)
	}
	arm, ok := MartloadCell(workload, scale, mode)
	if !ok {
		t.Fatalf("%s/%s/%s is not a martload cell", workload, scale, mode)
	}
	admitted, rowsEqual, points, err := MartloadSummarize(arm, record)
	if err != nil {
		t.Fatal(err)
	}
	opened, err := MartloadTasksOpened(record)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(record)
	return Sample{ExperimentID: "martload", WorkloadID: workload, Scale: scale, Mode: mode, System: "taskgate",
		Status: "pass", MartloadVerification: &MartloadEvidence{Version: MartloadEvidenceVersion, ArmID: arm.ArmID(),
			Phase: arm.Phase, Regime: arm.Regime, ProcessClass: "pilot", Admitted: admitted, RowsEqual: rowsEqual,
			Points: points, RootModel: MartloadToolManagedRoots, TasksOpened: opened,
			RecordSHA256: hex.EncodeToString(digest[:]), Record: record}}
}

func TestMartloadValidatorOnRetainedPilot(t *testing.T) {
	cases := []struct{ file, workload, scale, mode string }{
		{"row-m1-admission.json", MartloadAdmission, "row-m1", "admission"},
		{"block-m23-admission.json", MartloadAdmission, "block-m23", "admission"},
		{"block-m23-dependency.json", MartloadBudget, "block-m23", "dependency"},
		{"block-m23-outcome.json", MartloadBudget, "block-m23", "outcome"},
	}
	for _, c := range cases {
		sample := martloadSample(t, c.file, c.workload, c.scale, c.mode)
		if err := ValidateMartloadEvidence(sample); err != nil {
			t.Fatalf("%s: %v", c.file, err)
		}
	}
	// The pilot table, sealed: 5% Dependency admits 9 of 11 legitimate tasks.
	sample := martloadSample(t, "block-m23-dependency.json", MartloadBudget, "block-m23", "dependency")
	if point := sample.MartloadVerification.Points[2]; point.LegitimateCompleted != 9 || point.LegitimateTotal != 11 {
		t.Fatalf("5%% point = %+v", point)
	}
	// Mismatched cells and tampered tables are refused.
	wrong := martloadSample(t, "block-m23-outcome.json", MartloadBudget, "block-m23", "release")
	if err := ValidateMartloadEvidence(wrong); err == nil {
		t.Fatal("an Outcome grid passed as the Release cell")
	}
	tampered := martloadSample(t, "block-m23-dependency.json", MartloadBudget, "block-m23", "dependency")
	tampered.MartloadVerification.Points[0].LegitimateCompleted++
	if err := ValidateMartloadEvidence(tampered); err == nil {
		t.Fatal("a tampered sealed table was accepted")
	}
	block := martloadSample(t, "row-m1-admission.json", MartloadAdmission, "block-m23", "admission")
	if err := ValidateMartloadEvidence(block); err == nil {
		t.Fatal("a row-grain record passed as the block cell")
	}
}

// Every martload sample says how many fresh tasks its run opened, counted
// from the record: one for an admission cell, fifteen per budget point.
func TestMartloadEvidenceStatesTheTasksTheRecordOpened(t *testing.T) {
	admission := martloadSample(t, "row-m1-admission.json", MartloadAdmission, "row-m1", "admission")
	budget := martloadSample(t, "block-m23-dependency.json", MartloadBudget, "block-m23", "dependency")
	if admission.MartloadVerification.TasksOpened != 1 || budget.MartloadVerification.TasksOpened != 8*15 {
		t.Fatalf("tasks opened: admission %d, dependency %d", admission.MartloadVerification.TasksOpened,
			budget.MartloadVerification.TasksOpened)
	}
	budget.MartloadVerification.TasksOpened--
	if err := ValidateMartloadEvidence(budget); err == nil {
		t.Fatal("a forged task count was accepted")
	}
}
