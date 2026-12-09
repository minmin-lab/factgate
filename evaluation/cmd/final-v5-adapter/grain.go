package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"taskbound.local/agent-data-gateway/evaluation/internal/experiment"
)

// grainAdapter runs one E1 arm per sample through the sealed final-v5-grain
// tool (contract release v1.14, deployment-free segment "grain"). The tool
// provisions and removes its own wpmart-grain-* environment; the launcher
// passes the directory holding the four production binaries and the tool
// (TASKGATE_FINAL_V5_GRAIN_BIN) built from the campaign's frozen checkout.
type grainAdapter struct{ bin, repo string }

func newGrainAdapter(context.Context) (*grainAdapter, error) {
	bin := strings.TrimSpace(os.Getenv("TASKGATE_FINAL_V5_GRAIN_BIN"))
	if bin == "" {
		return nil, errors.New("TASKGATE_FINAL_V5_GRAIN_BIN is required")
	}
	for _, name := range []string{"final-v5-grain", "gateway", "oa-demo", "snapshot-index", "snapshot-sidecar-install"} {
		if info, err := os.Stat(filepath.Join(bin, name)); err != nil || info.IsDir() {
			return nil, fmt.Errorf("grain binary %s is missing", name)
		}
	}
	repo, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	return &grainAdapter{bin: bin, repo: repo}, nil
}

func (adapter *grainAdapter) Close() {}

func validGrainCell(operation experiment.AdapterOperation) bool {
	if operation.ExperimentID != "grain" {
		return false
	}
	_, ok := experiment.GrainCell(operation.WorkloadID, operation.Scale, operation.Mode)
	return ok
}

func (adapter *grainAdapter) Execute(ctx context.Context, operation experiment.AdapterOperation) experiment.Sample {
	arm, ok := experiment.GrainCell(operation.WorkloadID, operation.Scale, operation.Mode)
	if !ok || operation.ExperimentID != "grain" {
		return invalidSample(operation, "unsupported_source_controlled_grain_cell")
	}
	sample, err := adapter.run(ctx, operation, arm)
	if err == nil {
		err = experiment.ValidateGrainEvidence(sample)
	}
	if err != nil {
		writeAdapterFailureDiagnostic("grain", operation, err)
		if sample.SchemaVersion == 0 {
			sample = baseSample(operation, "taskgate")
		}
		sample.Status, sample.ErrorCode = "fail", "grain_arm_failed"
		sample.Reason = "a grain arm did not reach its pinned outcome with a complete record"
		return sample
	}
	return sample
}

func (adapter *grainAdapter) run(ctx context.Context, operation experiment.AdapterOperation, arm experiment.GrainArm) (result experiment.Sample, runErr error) {
	class := operation.CampaignClass
	if class != "pilot" && class != "publication" {
		return experiment.Sample{}, fmt.Errorf("grain arm needs a pilot or publication class, got %q", class)
	}
	out, err := os.MkdirTemp("", "taskgate-grain-"+arm.ArmID+"-")
	if err != nil {
		return experiment.Sample{}, err
	}
	defer os.RemoveAll(out)
	// Runs before the removal on every return path: the record and log survive
	// every later outcome of this sample. A failed copy fails the sample.
	defer func() {
		if _, err := retainToolFiles("grain", operation, out, arm.ArmID+".json", "tool.log"); err != nil && runErr == nil {
			result, runErr = experiment.Sample{}, err
		}
	}()
	timeLimit, err := time.ParseDuration(arm.TimeLimit)
	if err != nil {
		return experiment.Sample{}, err
	}
	args := []string{"-months", strconv.Itoa(arm.Months), "-grain", arm.Grain, "-width", arm.Width,
		"-bin", adapter.bin, "-out", out, "-repo", adapter.repo, "-timeout", arm.TimeLimit,
		"-warmups", strconv.Itoa(experiment.GrainReplayWarmups), "-samples", strconv.Itoa(experiment.GrainReplaySamples),
		"-class", class}
	if arm.LiftCaps {
		args = append(args, "-lift-caps")
	}
	started := time.Now()
	runCtx, cancel := context.WithTimeout(ctx, timeLimit+10*time.Minute)
	defer cancel()
	command := exec.CommandContext(runCtx, filepath.Join(adapter.bin, "final-v5-grain"), args...)
	// The adapter protocol forbids adapter stderr: the tool's own output goes
	// to a private log that is discarded with the arm's scratch directory.
	logFile, err := os.Create(filepath.Join(out, "tool.log"))
	if err != nil {
		return experiment.Sample{}, err
	}
	command.Stdout, command.Stderr = logFile, logFile
	toolErr := command.Run()
	_ = logFile.Close()
	if toolErr != nil {
		return experiment.Sample{}, fmt.Errorf("final-v5-grain: %w", toolErr)
	}
	record, err := os.ReadFile(filepath.Join(out, arm.ArmID+".json"))
	if err != nil {
		return experiment.Sample{}, err
	}
	outcome, err := experiment.GrainOutcome(record)
	if err != nil {
		return experiment.Sample{}, err
	}
	opened, err := experiment.GrainTasksOpened(record)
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
	sample.GrainVerification = &experiment.GrainEvidence{Version: experiment.GrainEvidenceVersion, ArmID: arm.ArmID,
		Months: arm.Months, Grain: arm.Grain, Width: arm.Width, CapsLifted: arm.LiftCaps, ProcessClass: class,
		Expectation: arm.Expect, Outcome: outcome, RootModel: experiment.GrainToolManagedRoots, TasksOpened: opened,
		RecordSHA256: recordDigest, Record: record}
	sample.Status = "pass"
	return sample, nil
}
