package experiment

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Rule C on the stderr channel (pilot-fill6-06, 2026-12-03): an adapter that
// explains a failed warmup with a versioned failure record keeps the run
// passing and the record retained; a free-text line, or a failure record that
// names an operation which passed, still fails the process.
func TestAdapterFailureRecordsForWarmupsKeepTheRunPassing(t *testing.T) {
	run := func(t *testing.T, records, warmupStatus string, free string) (error, string) {
		t.Helper()
		// A deployment-free execution: the runner opens the private stderr
		// channel for it, as the launcher does.
		t.Chdir("../../..")
		raw, err := os.ReadFile("evaluation/final-v5-wsl2/config/naiveledger.publication.json")
		if err != nil {
			t.Fatal(err)
		}
		var document map[string]any
		if err := json.Unmarshal(raw, &document); err != nil {
			t.Fatal(err)
		}
		document["campaign_class"], document["pilot_kind"] = "pilot", "nonprofile_smoke"
		document["campaign_id"], document["fresh_root_per_sample"] = "failure-records", true
		document["submission_commit"] = strings.Repeat("a", 40)
		encoded, _ := json.Marshal(document)
		directory := t.TempDir()
		configPath := filepath.Join(directory, "config.json")
		if err := os.WriteFile(configPath, encoded, 0o600); err != nil {
			t.Fatal(err)
		}
		config, _, err := LoadConfig(configPath, "naiveledger")
		if err != nil {
			t.Fatal(err)
		}
		config.Warmups, config.Samples = 1, 1
		config.Workloads = config.Workloads[:1]
		config.Workloads[0].Scales = config.Workloads[0].Scales[:1]
		selected := map[string]bool{}
		for _, workload := range config.Workloads {
			for _, scale := range workload.Scales {
				for _, mode := range workload.Modes {
					selected["naiveledger/"+workload.ID+"/"+scale+"/"+mode] = true
				}
			}
		}
		t.Setenv("TASKGATE_TEST_ADAPTER", "1")
		t.Setenv("TASKGATE_TEST_ADAPTER_WARMUP_STATUS", warmupStatus)
		t.Setenv("TASKGATE_TEST_ADAPTER_FAILURE_RECORDS", records)
		t.Setenv("TASKGATE_TEST_ADAPTER_STDERR", free)
		t.Setenv("TASKGATE_EXPERIMENT_CLASS", "pilot")
		t.Setenv("TASKGATE_CAMPAIGN_ID", config.CampaignID)
		stderrPath := filepath.Join(directory, "adapter.stderr")
		err = executeAdapterCampaignWithProfileSelection(config, "deployment-01", os.Args[0],
			filepath.Join(directory, "raw.jsonl"), nil, stderrPath, selected, 1)
		retained, _ := os.ReadFile(stderrPath)
		return err, string(retained)
	}
	t.Run("failed warmup with its failure record passes", func(t *testing.T) {
		err, retained := run(t, "failed", "fail", "")
		if err != nil {
			t.Fatalf("a failed warmup explained by its record failed the run: %v", err)
		}
		if !strings.Contains(retained, AdapterFailureDiagnosticV1Record) || !strings.Contains(retained, "-warmup-") {
			t.Fatalf("the failure record was not retained: %q", retained)
		}
	})
	t.Run("free-text stderr still fails", func(t *testing.T) {
		err, _ := run(t, "", "fail", "concurrency shared-root failed: free text")
		var recorded *RecordedFailuresError
		if !errors.As(err, &recorded) {
			t.Fatalf("free-text stderr was admitted: %v", err)
		}
	})
	t.Run("a record naming a passing operation fails", func(t *testing.T) {
		err, _ := run(t, "all", "pass", "")
		var recorded *RecordedFailuresError
		if !errors.As(err, &recorded) {
			t.Fatalf("a failure record for a passing operation was admitted: %v", err)
		}
	})
}
