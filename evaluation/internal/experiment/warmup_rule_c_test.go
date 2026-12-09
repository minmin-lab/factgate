package experiment

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// rewriteRawSamples applies change to every retained sample of a run's raw
// JSONL; the test fixtures below use it to set one outcome.
func rewriteRawSamples(t *testing.T, runDir string, appendWarmups bool, change func(*Sample) bool) {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(runDir, "raw", "*.jsonl"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("raw JSONL: %v", err)
	}
	changed := false
	for _, path := range paths {
		samples, err := ReadSamples([]string{path})
		if err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		for index := range samples {
			if !changed && change(&samples[index]) {
				changed = true
			}
		}
		if appendWarmups {
			// The fixture keeps no warmups: add one passing and one failed
			// warmup of the first cell, the outcomes a rule-C runner retains.
			for _, status := range []string{"pass", "fail"} {
				warmup := samples[0]
				warmup.Warmup, warmup.Status = true, status
				warmup.SampleID = warmup.SampleID + "-warmup-" + status
				if status == "fail" {
					warmup.ErrorCode = "naive_ledger_pair_measurement_failed"
				}
				samples = append(samples, warmup)
			}
			appendWarmups, changed = false, true
		}
		for index := range samples {
			line, err := json.Marshal(samples[index])
			if err != nil {
				t.Fatal(err)
			}
			out.Write(line)
			out.WriteByte('\n')
		}
		if err := os.WriteFile(path, []byte(out.String()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if !changed {
		t.Fatal("no sample matched the fixture change")
	}
}

// Rule C (AMENDMENT-v1.14, author decision 2026-12-02), finalizer: warmups are
// recorded and counted per cell, never judged; a failed warmup does not fail a
// cell whose pre-registered measured samples are all present and pass.
func TestFinalizerCountsWarmupsWithoutJudgingThem(t *testing.T) {
	runDir := buildPublicationEvidence(t, false)
	rewriteRawSamples(t, runDir, true, func(*Sample) bool { return false })
	summary, err := FinalizeRun(runDir)
	if err != nil || summary.Status != "pass" || !summary.PublicationEligible {
		t.Fatalf("a failed warmup failed the run: %+v %v", summary, err)
	}
	total, failed := 0, 0
	for _, cell := range summary.Cells {
		total += cell.WarmupTotal
		failed += cell.WarmupFailed
		if cell.Failed != 0 || cell.Invalid != 0 {
			t.Fatalf("a warmup was counted as a measurement: %+v", cell)
		}
		for _, failure := range cell.WarmupFailures {
			if failure.ErrorCode != "naive_ledger_pair_measurement_failed" || !strings.Contains(failure.SampleID, "warmup") {
				t.Fatalf("failed warmup not named with its error class: %+v", failure)
			}
		}
	}
	if total != 2 || failed != 1 {
		t.Fatalf("warmup_total=%d warmup_failed=%d, want 2/1", total, failed)
	}
	if _, err := SealRun(runDir); err != nil {
		t.Fatalf("a run passing with one failed warmup does not seal: %v", err)
	}
}

// Negative: a failed measured sample still fails its cell and the run, with
// the measured-sample reason (never a warmup).
func TestFinalizerStillFailsAFailedMeasuredSample(t *testing.T) {
	runDir := buildPublicationEvidence(t, false)
	rewriteRawSamples(t, runDir, false, func(sample *Sample) bool {
		if sample.Warmup || sample.Status != "pass" {
			return false
		}
		sample.Status, sample.ErrorCode = "fail", "test_fail"
		return true
	})
	summary, err := FinalizeRun(runDir)
	if err != nil || summary.Status != "fail" || summary.PublicationEligible {
		t.Fatalf("a failed measured sample passed: %+v %v", summary, err)
	}
	failed := 0
	for _, cell := range summary.Cells {
		failed += cell.Failed
		if cell.WarmupFailed != 0 {
			t.Fatalf("a measured failure was counted as a warmup: %+v", cell)
		}
	}
	if failed != 1 || !strings.Contains(strings.Join(summary.Reasons, "\n"), "one or more measured samples failed") {
		t.Fatalf("failed=%d reasons=%v", failed, summary.Reasons)
	}
}

func TestSplitExecutionProofWarmupStatus(t *testing.T) {
	warm := func(status string) Sample { return Sample{Warmup: true, Status: status} }
	measured := func(status string) Sample { return Sample{Status: status} }
	for _, testCase := range []struct {
		name          string
		status        string
		total, failed int
		samples       []Sample
		want          bool
	}{
		{"clean pass", "pass", 2, 0, []Sample{warm("pass"), warm("pass"), measured("pass")}, true},
		{"warmup failure recorded", "pass_with_warmup_failures", 2, 1, []Sample{warm("fail"), warm("pass"), measured("pass")}, true},
		{"warmup failure hidden as plain pass", "pass", 2, 0, []Sample{warm("fail"), warm("pass"), measured("pass")}, false},
		{"counts disagree with raw", "pass_with_warmup_failures", 2, 2, []Sample{warm("fail"), warm("pass"), measured("pass")}, false},
		{"measured failure", "pass", 1, 0, []Sample{warm("pass"), measured("fail")}, false},
		{"measured failure with warmup failure", "pass_with_warmup_failures", 1, 1, []Sample{warm("fail"), measured("invalid")}, false},
		{"recorded fail", "fail", 1, 0, []Sample{warm("pass"), measured("pass")}, false},
	} {
		if got := executionWarmupStatusConsistent(testCase.status, testCase.total, testCase.failed, testCase.samples); got != testCase.want {
			t.Fatalf("%s: got %v", testCase.name, got)
		}
	}
}

// Profile deployments: the launcher gate passes a run whose only failures are
// warmups and names them; a failed measured sample still fails the gate.
func TestProfileGateCountsWarmupsAndStillRefusesMeasuredFailures(t *testing.T) {
	record := func(warmup bool, status string, id string) ProfileCampaignSampleV1 {
		return ProfileCampaignSampleV1{Sample: Sample{Warmup: warmup, Status: status, SampleID: id, ErrorCode: "e"}}
	}
	records := []ProfileCampaignSampleV1{record(true, "fail", "w1"), record(true, "pass", "w2"), record(false, "pass", "s1")}
	total, failed, failures := ProfileCampaignWarmupCounts(records)
	if total != 2 || failed != 1 || len(failures) != 1 || failures[0].SampleID != "w1" ||
		ProfileCampaignMeasuredCount(records) != 1 {
		t.Fatalf("total=%d failed=%d failures=%v", total, failed, failures)
	}
	if !profileGateWarmupsMatch("pass_with_warmup_failures", 2, 1, failures, records, 2) ||
		profileGateWarmupsMatch("pass", 2, 1, failures, records, 2) ||
		profileGateWarmupsMatch("pass_with_warmup_failures", 2, 1, failures, records, 3) {
		t.Fatal("gate warmup status or pre-registered warmup count not enforced")
	}
}
