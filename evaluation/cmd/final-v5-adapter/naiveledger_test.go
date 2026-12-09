package main

import (
	"context"
	"os"
	"testing"

	"taskbound.local/agent-data-gateway/evaluation/internal/experiment"
)

// TestNaiveLedgerPairLive pairs the two ledgers on the 10^4 footprint against
// a migrated deployment-free Control database
// (TASKGATE_FINAL_V5_NAIVE_PAIR_TEST_DSN, initialized by final-v5-control-init).
func TestNaiveLedgerPairLive(t *testing.T) {
	dsn := os.Getenv("TASKGATE_FINAL_V5_NAIVE_PAIR_TEST_DSN")
	if dsn == "" {
		t.Skip("TASKGATE_FINAL_V5_NAIVE_PAIR_TEST_DSN is not set")
	}
	t.Setenv("TASKGATE_FINAL_V5_CONTROL_DSN", dsn)
	scale := os.Getenv("TASKGATE_FINAL_V5_NAIVE_PAIR_TEST_SCALE")
	if scale == "" {
		scale = "1e4"
	}
	operation := experiment.AdapterOperation{ExperimentID: "naiveledger", WorkloadID: experiment.NaiveLedgerPairWorkload,
		Scale: scale, Mode: "paired", SampleID: "naive-pair-test-" + t.Name(), RandomSeed: 20261201}
	sample, err := executeNaiveLedgerPair(context.Background(), operation)
	if err != nil {
		t.Fatal(err)
	}
	pair := sample.NaiveLedgerVerification
	t.Logf("%s: production %.1f ms (%d objects, %d bytes), naive %.1f ms (%d rows, %d bytes)",
		scale, pair.Production.CandidateSettleMS, pair.Production.StoredRows, pair.Production.StoredBytes,
		pair.Naive.CandidateSettleMS, pair.Naive.StoredRows, pair.Naive.StoredBytes)
	if sample.Status != "pass" {
		t.Fatalf("paired sample did not pass: %+v", sample)
	}
}

// TestNaiveLedgerBitmapLive runs the adapter's bitmap pair at 10^4 (both
// overlaps) against a migrated deployment-free Control database.
func TestNaiveLedgerBitmapLive(t *testing.T) {
	dsn := os.Getenv("TASKGATE_FINAL_V5_NAIVE_PAIR_TEST_DSN")
	if dsn == "" {
		t.Skip("TASKGATE_FINAL_V5_NAIVE_PAIR_TEST_DSN is not set")
	}
	t.Setenv("TASKGATE_FINAL_V5_CONTROL_DSN", dsn)
	adapter := &naiveLedgerAdapter{}
	defer adapter.Close()
	for _, scale := range []string{"1e4-o0", "1e4-o100"} {
		sample := adapter.Execute(context.Background(), experiment.AdapterOperation{ExperimentID: "naiveledger",
			WorkloadID: experiment.NaiveLedgerBitmapWorkload, Scale: scale, Mode: "paired",
			SampleID: "bitmap-test-" + scale, RandomSeed: 20261201})
		if sample.Status != "pass" {
			t.Fatalf("%s: %+v", scale, sample)
		}
		pair := sample.NaiveBitmapVerification
		t.Logf("%s: production %.1f ms, naive %.1f ms", scale, pair.Production.CandidateSettleMS, pair.Naive.CandidateSettleMS)
	}
}
