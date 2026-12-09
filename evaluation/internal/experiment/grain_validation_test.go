package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The retained E1 pilot records (review-2026-12/e1-grain-results.md, pilot
// class) are what the sealed segment's samples carry; the validator must
// accept each against its cell and reject it against any other.
func grainSample(t *testing.T, file, workload, scale, mode string) Sample {
	t.Helper()
	record, err := os.ReadFile(filepath.Join("testdata", "grain-pilot", file))
	if err != nil {
		t.Fatal(err)
	}
	arm, ok := GrainCell(workload, scale, mode)
	if !ok {
		t.Fatalf("%s/%s/%s is not a grain cell", workload, scale, mode)
	}
	outcome, err := GrainOutcome(record)
	if err != nil {
		t.Fatal(err)
	}
	opened, err := GrainTasksOpened(record)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(record)
	return Sample{ExperimentID: "grain", WorkloadID: workload, Scale: scale, Mode: mode, System: "taskgate",
		Status: "pass", GrainVerification: &GrainEvidence{Version: GrainEvidenceVersion, ArmID: arm.ArmID,
			Months: arm.Months, Grain: arm.Grain, Width: arm.Width, CapsLifted: arm.LiftCaps, ProcessClass: "pilot",
			Expectation: arm.Expect, Outcome: outcome, RootModel: GrainToolManagedRoots, TasksOpened: opened,
			RecordSHA256: hex.EncodeToString(digest[:]), Record: record}}
}

func TestGrainValidatorAcceptsRetainedPilotArms(t *testing.T) {
	for _, c := range []struct{ file, workload, scale, mode string }{
		{"block-m1-narrow.json", "grain-block-v1", "m1-narrow", "default"},
		{"row-m1-narrow.json", "grain-row-v1", "m1-narrow", "default"},
		{"row-m4-narrow.json", "grain-row-capped-v1", "m4-narrow", "default"},
		{"row-m4-narrow-lifted.json", "grain-row-capped-v1", "m4-narrow", "lifted"},
		{"row-m1-wide.json", "grain-row-capped-v1", "m1-wide", "default"},
		{"row-m1-wide-lifted.json", "grain-row-capped-v1", "m1-wide", "lifted"},
	} {
		if err := ValidateGrainEvidence(grainSample(t, c.file, c.workload, c.scale, c.mode)); err != nil {
			t.Fatalf("%s: %v", c.file, err)
		}
	}
}

func TestGrainValidatorRejectsCapAndOutcomeMismatches(t *testing.T) {
	// A lifted record presented as the default-cap cell, and the reverse.
	sample := grainSample(t, "row-m4-narrow-lifted.json", "grain-row-capped-v1", "m4-narrow", "lifted")
	sample.Mode = "default"
	if err := ValidateGrainEvidence(sample); err == nil {
		t.Fatal("a lifted record passed as the default-cap cell")
	}
	sample = grainSample(t, "row-m4-narrow.json", "grain-row-capped-v1", "m4-narrow", "default")
	sample.GrainVerification.CapsLifted = true
	if err := ValidateGrainEvidence(sample); err == nil || !strings.Contains(err.Error(), "size-cap") {
		t.Fatalf("a forged cap state was accepted: %v", err)
	}
	// The process class must be the record's.
	sample = grainSample(t, "block-m1-narrow.json", "grain-block-v1", "m1-narrow", "default")
	sample.GrainVerification.ProcessClass = "publication"
	if err := ValidateGrainEvidence(sample); err == nil {
		t.Fatal("a pilot-class record passed as a publication-class arm")
	}
	// Tampered bytes break the digest.
	sample = grainSample(t, "block-m1-narrow.json", "grain-block-v1", "m1-narrow", "default")
	sample.GrainVerification.Record = append([]byte(nil), sample.GrainVerification.Record...)
	sample.GrainVerification.Record[10] ^= 1
	if err := ValidateGrainEvidence(sample); err == nil {
		t.Fatal("tampered record accepted")
	}
	// Row grain at 12 and 23 months is not a sealed cell.
	for _, scale := range []string{"m12-narrow", "m23-narrow"} {
		for _, mode := range []string{"default", "lifted"} {
			for _, workload := range []string{"grain-row-v1", "grain-row-capped-v1"} {
				if _, ok := GrainCell(workload, scale, mode); ok {
					t.Fatalf("row %s %s is a sealed cell", scale, mode)
				}
			}
		}
	}
}

// The root model is the record's: one task for an arm that reached its
// workload, none for one refused at compile, and a sample cannot claim
// otherwise.
func TestGrainEvidenceStatesTheTasksTheRecordOpened(t *testing.T) {
	passed := grainSample(t, "block-m1-narrow.json", "grain-block-v1", "m1-narrow", "default")
	refused := grainSample(t, "row-m4-narrow.json", "grain-row-capped-v1", "m4-narrow", "default")
	if passed.GrainVerification.TasksOpened != 1 || refused.GrainVerification.TasksOpened != 0 {
		t.Fatalf("tasks opened: pass arm %d, refused arm %d", passed.GrainVerification.TasksOpened,
			refused.GrainVerification.TasksOpened)
	}
	passed.GrainVerification.TasksOpened = 2
	if err := ValidateGrainEvidence(passed); err == nil {
		t.Fatal("a forged task count was accepted")
	}
	refused.GrainVerification.RootModel = ""
	if err := ValidateGrainEvidence(refused); err == nil {
		t.Fatal("a sample without its root model was accepted")
	}
}
