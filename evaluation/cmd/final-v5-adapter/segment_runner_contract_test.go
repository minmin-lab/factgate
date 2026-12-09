package main

// The adapter/runner contract of the deployment-free segments: every sample
// is produced by the segment's real adapter code path (its external tool
// replaced by a stub that writes a schema-valid record, or by a recorded tool
// output) and then pushed through the runner's own per-sample validation with
// the segment's publication config, overridden the way the launchers override
// it. The adapter's validator and the runner's validator each passed on their
// own while the pair rejected every martload sample of the 2026-12-02
// rehearsal; this is the test that was missing.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"taskbound.local/agent-data-gateway/evaluation/internal/experiment"
)

func repositoryRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// launcherConfig loads a segment's publication config with the overrides
// run-nonprofile-smoke.sh applies (pilot, nonprofile_smoke, fresh roots).
func launcherConfig(t *testing.T, root, name, experimentID string) experiment.Config {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, "evaluation", "final-v5-wsl2", "config", name))
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatal(err)
	}
	document["campaign_class"] = "pilot"
	document["pilot_kind"] = "nonprofile_smoke"
	document["campaign_id"] = "contract-test-" + experimentID
	document["submission_commit"] = strings.Repeat("a", 40)
	document["fresh_root_per_sample"] = true
	encoded, _ := json.MarshalIndent(document, "", "  ")
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	config, _, err := experiment.LoadConfig(path, experimentID)
	if err != nil {
		t.Fatalf("launcher config %s: %v", name, err)
	}
	return config
}

// stubTool writes an executable that copies <fixtures>/<key>.json to the
// file the real tool would write in -out. key and the output name are
// computed from the tool's own arguments by the shell expressions given.
func stubTool(t *testing.T, dir, name, keyExpr, outExpr string) {
	t.Helper()
	script := `#!/usr/bin/env bash
set -euo pipefail
args=("$@"); out=""; months=""; grain=""; width=""; phases=""; lifted=""; dep=""; outc=""; rel=""
for ((i=0; i<${#args[@]}; i++)); do
  case "${args[$i]}" in
    -out) out="${args[$((i+1))]}" ;;
    -months) months="${args[$((i+1))]}" ;;
    -grain) grain="${args[$((i+1))]}" ;;
    -width) width="${args[$((i+1))]}" ;;
    -phases) phases="${args[$((i+1))]}" ;;
    -lift-caps) lifted="-lifted" ;;
    -dependency-grid) dep="${args[$((i+1))]}" ;;
    -outcome-grid) outc="${args[$((i+1))]}" ;;
    -release-grid) rel="${args[$((i+1))]}" ;;
  esac
done
regime=""; [[ -n "$dep" ]] && regime="-dependency"; [[ -n "$outc" ]] && regime="-outcome"; [[ -n "$rel" ]] && regime="-release"
key="` + keyExpr + `"
echo "stub ` + name + ` $key" > "$out/tool.log"
cp "$STUB_FIXTURES/$key.json" "$out/` + outExpr + `"
`
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
}

func placeholderBinaries(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

func writeFixture(t *testing.T, dir, key string, value any) {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, key+".json"), encoded, 0o600); err != nil {
		t.Fatal(err)
	}
}

func requireRetained(t *testing.T, retain, segment string, files ...string) {
	t.Helper()
	matches, _ := filepath.Glob(filepath.Join(retain, segment, "*"))
	if len(matches) == 0 {
		t.Fatalf("%s retained nothing under %s", segment, retain)
	}
	for _, dir := range matches {
		for _, file := range files {
			if _, err := os.Stat(filepath.Join(dir, file)); err != nil {
				t.Fatalf("%s sample %s did not retain %s", segment, filepath.Base(dir), file)
			}
		}
	}
}

func martloadFixture(arm experiment.MartloadArm, regime string) map[string]any {
	record := map[string]any{"schema": experiment.MartloadRecordSchema, "experiment_class": "pilot",
		"arm_id": arm.ArmID(), "months": arm.Months, "grain": arm.Grain, "gateway_settlement_timeout": "120s",
		"outcome": map[string]any{"status": "pass"}}
	admission := map[string]any{"task_id": "", "statements": []any{}}
	if arm.Phase == "admission" {
		statements := []any{}
		for index := 0; index < 47; index++ {
			statements = append(statements, map[string]any{"id": fmt.Sprintf("s%02d", index), "shape": "S07",
				"admitted": true, "query_status": "COMPLETED", "dependency_matches_independent_count": true,
				"rows_equal_direct_sql": true})
		}
		for _, shape := range []string{"N1", "N2", "N3", "N4", "N5"} {
			admit := shape == "N3" || (shape == "N5" && arm.Grain == "row")
			statements = append(statements, map[string]any{"id": shape, "shape": shape, "negative_control": true, "admitted": admit})
		}
		admission = map[string]any{"task_id": "task-admission", "statements": statements}
	}
	record["admission"] = admission
	budget := []any{}
	if arm.Phase == "budget" {
		for index, value := range strings.Split(experiment.MartloadGrids[regime], ",") {
			number, _ := strconv.ParseFloat(value, 64)
			limits := map[string]any{"Release": 1_000_000_000, "Dependency": 1_000_000_000_000, "Outcome": 1_000_000}
			point := map[string]any{"regime": regime, "legitimate_completed": 11, "legitimate_total": 11}
			switch regime {
			case "dependency":
				point["fraction_of_mart_facts"] = number
				limits["Dependency"] = int64(number * 96600)
			case "outcome":
				limits["Outcome"] = int64(number)
			default:
				limits["Release"] = int64(number)
			}
			point["limits"] = limits
			tasks := []any{}
			for task := 1; task <= 15; task++ {
				kind, id := "legitimate", fmt.Sprintf("L%02d", task)
				if task > 11 {
					kind, id = "sweep", fmt.Sprintf("SW%d", task-11)
				}
				tasks = append(tasks, map[string]any{"id": id, "kind": kind, "task_id": fmt.Sprintf("task-%d-%s", index, id),
					"completed": true, "all_charges_match_independent_count": true,
					"all_admissions_match_prediction": true, "all_refusals_leave_ledger_unchanged": true})
			}
			point["tasks"] = tasks
			budget = append(budget, point)
		}
	}
	record["budget"] = budget
	return record
}

func TestMartloadSamplesPassTheRunner(t *testing.T) {
	root := repositoryRoot(t)
	t.Chdir(root)
	config := launcherConfig(t, root, "martload.publication.json", "martload")
	bin, fixtures, retain := t.TempDir(), t.TempDir(), t.TempDir()
	stubTool(t, bin, "final-v5-martload", "${grain}-m${months}-${phases}${regime}", `e5-${grain}-m${months}.json`)
	placeholderBinaries(t, bin, "gateway", "oa-demo", "snapshot-index", "snapshot-sidecar-install")
	for _, cell := range [][3]string{{experiment.MartloadAdmission, "block-m23", "admission"},
		{experiment.MartloadAdmission, "row-m1", "admission"}, {experiment.MartloadBudget, "block-m23", "dependency"},
		{experiment.MartloadBudget, "block-m23", "outcome"}, {experiment.MartloadBudget, "block-m23", "release"}} {
		arm, ok := experiment.MartloadCell(cell[0], cell[1], cell[2])
		if !ok {
			t.Fatalf("cell %v is not in the matrix", cell)
		}
		key := fmt.Sprintf("%s-m%d-%s", arm.Grain, arm.Months, arm.Phase)
		if arm.Regime != "" {
			key += "-" + arm.Regime
		}
		writeFixture(t, fixtures, key, martloadFixture(arm, arm.Regime))
	}
	t.Setenv("STUB_FIXTURES", fixtures)
	t.Setenv("TASKGATE_FINAL_V5_MARTLOAD_BIN", bin)
	t.Setenv(ToolRetainDirEnv, retain)
	adapter, err := newMartloadAdapter(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	passed := 0
	err = experiment.ValidateSegmentSamples(config, "deployment-01", func(operation experiment.AdapterOperation) experiment.Sample {
		sample := adapter.Execute(context.Background(), operation)
		if sample.Status == "pass" {
			passed++
		}
		return sample
	})
	if err != nil {
		t.Fatalf("the runner rejects martload samples: %v", err)
	}
	if passed != 5 {
		t.Fatalf("%d of 5 martload samples passed the adapter", passed)
	}
	requireRetained(t, retain, "martload", "tool.log")
}

func grainFixture(arm experiment.GrainArm) map[string]any {
	record := map[string]any{"schema": experiment.GrainRecordSchema, "experiment": "grain", "experiment_class": "pilot",
		"arm_id": arm.ArmID, "months": arm.Months, "grain": arm.Grain, "width": arm.Width, "arm_timeout": arm.TimeLimit,
		"size_caps_lifted": arm.LiftCaps}
	if arm.Expect != experiment.GrainExpectPass {
		record["outcome"] = map[string]any{"status": "fail", "phase": "compile",
			"error": "snapshot-index: snapshot publication size limit exceeded"}
		return record
	}
	diagnostic := map[string]any{}
	if arm.LiftCaps {
		diagnostic["experiment_size_caps_lifted"] = true
	}
	ms := make([]float64, experiment.GrainReplaySamples)
	for index := range ms {
		ms[index] = 1
	}
	record["gateway"] = map[string]any{"activation_diagnostic": diagnostic}
	record["task"] = map[string]any{"task_id": "task-" + arm.ArmID}
	record["queries"] = []any{map[string]any{"name": "q1", "dependency_matches_independent_count": true,
		"replay": map[string]any{"warmups": experiment.GrainReplayWarmups, "samples": experiment.GrainReplaySamples,
			"ms": ms, "charged_total": map[string]any{"Release": 0, "Dependency": 0, "Outcome": 0}}}}
	record["outcome"] = map[string]any{"status": "pass"}
	return record
}

func TestGrainSamplesPassTheRunner(t *testing.T) {
	root := repositoryRoot(t)
	t.Chdir(root)
	config := launcherConfig(t, root, "grain.publication.json", "grain")
	bin, fixtures, retain := t.TempDir(), t.TempDir(), t.TempDir()
	stubTool(t, bin, "final-v5-grain", "${grain}-m${months}-${width}${lifted}", `${grain}-m${months}-${width}${lifted}.json`)
	placeholderBinaries(t, bin, "gateway", "oa-demo", "snapshot-index", "snapshot-sidecar-install")
	cells := 0
	for _, workload := range config.Workloads {
		for _, scale := range workload.Scales {
			for _, mode := range workload.Modes {
				arm, ok := experiment.GrainCell(workload.ID, scale, mode)
				if !ok {
					t.Fatalf("grain config cell %s/%s/%s is not in the arm matrix", workload.ID, scale, mode)
				}
				writeFixture(t, fixtures, arm.ArmID, grainFixture(arm))
				cells++
			}
		}
	}
	t.Setenv("STUB_FIXTURES", fixtures)
	t.Setenv("TASKGATE_FINAL_V5_GRAIN_BIN", bin)
	t.Setenv(ToolRetainDirEnv, retain)
	adapter, err := newGrainAdapter(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	passed := 0
	err = experiment.ValidateSegmentSamples(config, "deployment-01", func(operation experiment.AdapterOperation) experiment.Sample {
		sample := adapter.Execute(context.Background(), operation)
		if sample.Status == "pass" {
			passed++
		}
		return sample
	})
	if err != nil {
		t.Fatalf("the runner rejects grain samples: %v", err)
	}
	if passed == 0 || passed%cells != 0 {
		t.Fatalf("%d grain samples passed the adapter for %d cells", passed, cells)
	}
	requireRetained(t, retain, "grain", "tool.log")
}

// The mutation driver is replaced by a stub `go` on PATH that writes the
// committed results of the last full campaign (a recorded tool output).
func TestMutationSampleAsEmittedPassesTheRunner(t *testing.T) {
	root := repositoryRoot(t)
	t.Chdir(root)
	config := launcherConfig(t, root, "mutation.publication.json", "mutation")
	stub, retain := t.TempDir(), t.TempDir()
	script := `#!/usr/bin/env bash
set -euo pipefail
out=""; args=("$@")
for ((i=0; i<${#args[@]}; i++)); do [[ "${args[$i]}" == -out ]] && out="${args[$((i+1))]}"; done
mkdir -p "$out"
cp "` + filepath.Join(root, "evaluation", "mutation", "results", "results.json") + `" "$out/results.json"
echo "stub mutation driver"
`
	if err := os.WriteFile(filepath.Join(stub, "go"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", stub+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("CONTROL_TEST_POSTGRES_DSN", "postgres://unused")
	t.Setenv("BUSINESS_TEST_POSTGRES_DSN", "postgres://unused")
	t.Setenv(ToolRetainDirEnv, retain)
	adapter, err := newMutationAdapter(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var status []string
	err = experiment.ValidateSegmentSamples(config, "deployment-01", func(operation experiment.AdapterOperation) experiment.Sample {
		sample := adapter.Execute(context.Background(), operation)
		status = append(status, sample.Status+"/"+sample.ErrorCode)
		return sample
	})
	if err != nil {
		t.Fatalf("the runner rejects the mutation sample: %v (adapter: %v)", err, status)
	}
	for _, value := range status {
		if value != "pass/" {
			t.Fatalf("mutation adapter did not pass on the recorded report: %v", status)
		}
	}
	requireRetained(t, retain, "mutation", "results.json", "driver.log")
}

// shrinkConfig keeps the segment's cells and rules but one sample per cell,
// one process, and, when keep is not nil, only the scales it accepts, so a
// database-backed contract test stays short. The per-sample runner rules do
// not depend on these counts.
func shrinkConfig(config experiment.Config, keep func(scale string) bool) experiment.Config {
	config.Samples, config.ProcessReplicates = 1, 0
	var workloads []experiment.Workload
	for _, workload := range config.Workloads {
		var scales []string
		for _, scale := range workload.Scales {
			if keep == nil || keep(scale) {
				scales = append(scales, scale)
			}
		}
		if len(scales) > 0 {
			workload.Scales = scales
			workloads = append(workloads, workload)
		}
	}
	config.Workloads = workloads
	return config
}

func requireAllPass(t *testing.T, segment string, statuses []string) {
	t.Helper()
	if len(statuses) == 0 {
		t.Fatalf("%s emitted no sample", segment)
	}
	for _, status := range statuses {
		// A structured-rejection cell passes with the production code it
		// expects as its error code.
		if !strings.HasPrefix(status, "pass/") {
			t.Fatalf("%s adapter samples: %v", segment, statuses)
		}
	}
}

// The naive-ledger pair settles through a real Control store, so this one
// needs the segment's backend: a fresh PostgreSQL initialized by
// final-v5-control-init, named by TASKGATE_FINAL_V5_CONTROL_DSN.
func TestNaiveLedgerSamplesPassTheRunner(t *testing.T) {
	if os.Getenv("TASKGATE_FINAL_V5_CONTROL_DSN") == "" {
		t.Skip("TASKGATE_FINAL_V5_CONTROL_DSN (a control-init database) is required")
	}
	root := repositoryRoot(t)
	t.Chdir(root)
	config := shrinkConfig(launcherConfig(t, root, "naiveledger.publication.json", "naiveledger"),
		func(scale string) bool { return strings.HasPrefix(scale, "1e4") })
	adapter, err := newNaiveLedgerAdapter(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer adapter.Close()
	var statuses []string
	err = experiment.ValidateSegmentSamples(config, "deployment-01", func(operation experiment.AdapterOperation) experiment.Sample {
		sample := adapter.Execute(context.Background(), operation)
		statuses = append(statuses, sample.Status+"/"+sample.ErrorCode)
		return sample
	})
	if err != nil {
		t.Fatalf("the runner rejects naive-ledger samples: %v (adapter: %v)", err, statuses)
	}
	requireAllPass(t, "naiveledger", statuses)
}

// The compiler cells compare against a PostgreSQL oracle loaded with
// db/init/08-final-v5-compiler-fixture.sql (TASKGATE_FINAL_V5_COMPILER_DSN).
func TestCompilerSamplesPassTheRunner(t *testing.T) {
	if os.Getenv("TASKGATE_FINAL_V5_COMPILER_DSN") == "" {
		t.Skip("TASKGATE_FINAL_V5_COMPILER_DSN (the compiler fixture database) is required")
	}
	root := repositoryRoot(t)
	t.Chdir(root)
	config := shrinkConfig(launcherConfig(t, root, "compiler-scale.example.json", "compiler"), nil)
	adapter, err := newCompilerAdapter(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer adapter.Close()
	var statuses []string
	err = experiment.ValidateSegmentSamples(config, "deployment-01", func(operation experiment.AdapterOperation) experiment.Sample {
		sample := adapter.Execute(context.Background(), operation)
		statuses = append(statuses, sample.Status+"/"+sample.ErrorCode)
		return sample
	})
	if err != nil {
		t.Fatalf("the runner rejects compiler samples: %v (adapter: %v)", err, statuses)
	}
	requireAllPass(t, "compiler", statuses)
}
