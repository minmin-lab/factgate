package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"taskbound.local/agent-data-gateway/evaluation/internal/experiment"
)

// martloadAdapter runs one E5 cell per sample through the sealed
// final-v5-martload tool (contract release v1.14, deployment-free segment
// "martload"); the tool provisions and removes its own wpe5-* environment. The
// launcher passes the directory with the tool and the four production
// binaries built from the frozen checkout (TASKGATE_FINAL_V5_MARTLOAD_BIN).
type martloadAdapter struct{ bin, repo string }

func newMartloadAdapter(context.Context) (*martloadAdapter, error) {
	bin := strings.TrimSpace(os.Getenv("TASKGATE_FINAL_V5_MARTLOAD_BIN"))
	if bin == "" {
		return nil, errors.New("TASKGATE_FINAL_V5_MARTLOAD_BIN is required")
	}
	for _, name := range []string{"final-v5-martload", "gateway", "oa-demo", "snapshot-index", "snapshot-sidecar-install"} {
		if info, err := os.Stat(filepath.Join(bin, name)); err != nil || info.IsDir() {
			return nil, fmt.Errorf("martload binary %s is missing", name)
		}
	}
	repo, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	return &martloadAdapter{bin: bin, repo: repo}, nil
}

func (adapter *martloadAdapter) Close() {}

func validMartloadCell(operation experiment.AdapterOperation) bool {
	_, ok := experiment.MartloadCell(operation.WorkloadID, operation.Scale, operation.Mode)
	return operation.ExperimentID == "martload" && ok
}

func (adapter *martloadAdapter) Execute(ctx context.Context, operation experiment.AdapterOperation) experiment.Sample {
	arm, ok := experiment.MartloadCell(operation.WorkloadID, operation.Scale, operation.Mode)
	if !ok || operation.ExperimentID != "martload" {
		return invalidSample(operation, "unsupported_source_controlled_martload_cell")
	}
	sample, err := adapter.run(ctx, operation, arm)
	if err == nil {
		err = experiment.ValidateMartloadEvidence(sample)
	}
	if err != nil {
		writeAdapterFailureDiagnostic("martload", operation, err)
		if sample.SchemaVersion == 0 {
			sample = baseSample(operation, "taskgate")
		}
		sample.Status, sample.ErrorCode = "fail", "martload_run_failed"
		sample.Reason = "a martload cell did not complete with its consistency checks"
	}
	return sample
}

func (adapter *martloadAdapter) run(ctx context.Context, operation experiment.AdapterOperation, arm experiment.MartloadArm) (result experiment.Sample, runErr error) {
	class := operation.CampaignClass
	if class != "pilot" && class != "publication" {
		return experiment.Sample{}, fmt.Errorf("martload needs a pilot or publication class, got %q", class)
	}
	out, err := os.MkdirTemp("", "taskgate-martload-")
	if err != nil {
		return experiment.Sample{}, err
	}
	defer os.RemoveAll(out)
	// Registered after the removal, so it runs first, on every return path and
	// before Execute validates anything: the tool's record and log survive
	// every later outcome of this sample. A failed copy fails the sample.
	defer func() {
		if _, err := retainToolFiles("martload", operation, out, "e5-"+arm.ArmID()+".json", "tool.log"); err != nil && runErr == nil {
			result, runErr = experiment.Sample{}, err
		}
	}()
	args := append(arm.Args(), "-bin", adapter.bin, "-out", out, "-repo", adapter.repo, "-class", class)
	started := time.Now()
	runCtx, cancel := context.WithTimeout(ctx, 4*time.Hour)
	defer cancel()
	command := exec.CommandContext(runCtx, filepath.Join(adapter.bin, "final-v5-martload"), args...)
	// No adapter stderr: the tool's output goes to a discarded private log.
	logFile, err := os.Create(filepath.Join(out, "tool.log"))
	if err != nil {
		return experiment.Sample{}, err
	}
	command.Stdout, command.Stderr = logFile, logFile
	toolErr := command.Run()
	_ = logFile.Close()
	if toolErr != nil {
		return experiment.Sample{}, fmt.Errorf("final-v5-martload: %w", toolErr)
	}
	record, err := os.ReadFile(filepath.Join(out, "e5-"+arm.ArmID()+".json"))
	if err != nil {
		return experiment.Sample{}, err
	}
	admitted, rowsEqual, points, err := experiment.MartloadSummarize(arm, record)
	if err != nil {
		return experiment.Sample{}, err
	}
	opened, err := experiment.MartloadTasksOpened(record)
	if err != nil {
		return experiment.Sample{}, err
	}
	record, recordDigest, err := experiment.CanonicalToolRecord(record)
	if err != nil {
		return experiment.Sample{}, err
	}
	sample := baseSample(operation, "taskgate")
	sample.ClientFullDrainMS = durationMS(time.Since(started))
	sample.ClientAvailableMS = sample.ClientFullDrainMS
	sample.MartloadVerification = &experiment.MartloadEvidence{Version: experiment.MartloadEvidenceVersion,
		ArmID: arm.ArmID(), Phase: arm.Phase, Regime: arm.Regime, ProcessClass: class, Admitted: admitted,
		RowsEqual: rowsEqual, Points: points, RootModel: experiment.MartloadToolManagedRoots, TasksOpened: opened,
		RecordSHA256: recordDigest, Record: record}
	sample.Status = "pass"
	return sample, nil
}
