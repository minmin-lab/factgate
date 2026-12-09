package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"taskbound.local/agent-data-gateway/evaluation/internal/experiment"
	"taskbound.local/agent-data-gateway/evaluation/mutation"
)

// mutationAdapter runs the whole E4 mutation catalogue once per sample
// (contract release v1.14, deployment-free segment "mutation"): the frozen
// driver evaluation/cmd/mutation against the campaign's frozen checkout, with
// the fresh backend's PostgreSQL DSNs so no DSN-gated suite is skipped.
type mutationAdapter struct{ repo string }

func newMutationAdapter(context.Context) (*mutationAdapter, error) {
	if os.Getenv("CONTROL_TEST_POSTGRES_DSN") == "" || os.Getenv("BUSINESS_TEST_POSTGRES_DSN") == "" {
		return nil, errors.New("the mutation segment needs CONTROL_TEST_POSTGRES_DSN and BUSINESS_TEST_POSTGRES_DSN")
	}
	repo, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	if _, err := mutation.LoadCatalogue(filepath.Join(repo, "evaluation", "mutation")); err != nil {
		return nil, err
	}
	return &mutationAdapter{repo: repo}, nil
}

func (adapter *mutationAdapter) Close() {}

func validMutationCell(operation experiment.AdapterOperation) bool {
	return operation.ExperimentID == "mutation" && operation.WorkloadID == experiment.MutationWorkload &&
		operation.Scale == experiment.MutationScale && operation.Mode == experiment.MutationMode
}

func (adapter *mutationAdapter) Execute(ctx context.Context, operation experiment.AdapterOperation) experiment.Sample {
	if !validMutationCell(operation) {
		return invalidSample(operation, "unsupported_source_controlled_mutation_cell")
	}
	sample, err := adapter.run(ctx, operation)
	if err == nil {
		err = experiment.ValidateMutationEvidence(sample)
	}
	if err != nil {
		writeAdapterFailureDiagnostic("mutation", operation, err)
		if sample.SchemaVersion == 0 {
			sample = baseSample(operation, "taskgate")
		}
		sample.Status, sample.ErrorCode = "fail", "mutation_run_failed"
		sample.Reason = "the mutation catalogue did not complete with a verified report"
		return sample
	}
	return sample
}

func (adapter *mutationAdapter) run(ctx context.Context, operation experiment.AdapterOperation) (result experiment.Sample, runErr error) {
	dir := filepath.Join(adapter.repo, "evaluation", "mutation")
	catalogue, err := mutation.LoadCatalogue(dir)
	if err != nil {
		return experiment.Sample{}, err
	}
	catalogueBytes, err := os.ReadFile(filepath.Join(dir, "mutants.json"))
	if err != nil {
		return experiment.Sample{}, err
	}
	work, err := os.MkdirTemp("", "taskgate-mutation-")
	if err != nil {
		return experiment.Sample{}, err
	}
	defer os.RemoveAll(work)
	// Runs before the removal on every return path: the driver's report and
	// log survive every later outcome of this sample.
	defer func() {
		if _, err := retainToolFiles("mutation", operation, work, filepath.Join("out", "results.json"),
			filepath.Join("out", "results.md"), "driver.log"); err != nil && runErr == nil {
			result, runErr = experiment.Sample{}, err
		}
	}()
	started := time.Now()
	runCtx, cancel := context.WithTimeout(ctx, 6*time.Hour)
	defer cancel()
	command := exec.CommandContext(runCtx, "go", "run", "./evaluation/cmd/mutation", "-root", adapter.repo,
		"-scratch", filepath.Join(work, "scratch"), "-out", filepath.Join(work, "out"))
	command.Dir = adapter.repo
	// The adapter protocol forbids adapter stderr: the driver's progress goes
	// to a private log discarded with the scratch tree (the per-suite logs the
	// report needs are inside results.json).
	logFile, err := os.Create(filepath.Join(work, "driver.log"))
	if err != nil {
		return experiment.Sample{}, err
	}
	command.Stdout, command.Stderr = logFile, logFile
	toolErr := command.Run()
	_ = logFile.Close()
	if toolErr != nil {
		return experiment.Sample{}, fmt.Errorf("mutation driver: %w", toolErr)
	}
	reportBytes, err := os.ReadFile(filepath.Join(work, "out", "results.json"))
	if err != nil {
		return experiment.Sample{}, err
	}
	var report mutation.Report
	if err := json.Unmarshal(reportBytes, &report); err != nil {
		return experiment.Sample{}, err
	}
	rows, counts := experiment.MutationRowsFromReport(report)
	suites := make([]string, 0, len(report.Suites))
	for _, suite := range report.Suites {
		suites = append(suites, suite.ID)
	}
	catalogueDigest := sha256.Sum256(catalogueBytes)
	reportBytes, reportDigest, err := experiment.CanonicalToolRecord(reportBytes)
	if err != nil {
		return experiment.Sample{}, err
	}
	sample := baseSample(operation, "taskgate")
	sample.ClientFullDrainMS = durationMS(time.Since(started))
	sample.ClientAvailableMS = sample.ClientFullDrainMS
	sample.MutationVerification = &experiment.MutationEvidence{Version: experiment.MutationEvidenceVersion,
		CatalogueSchema: catalogue.Schema, CatalogueSHA256: hex.EncodeToString(catalogueDigest[:]),
		Mutants: len(catalogue.Mutants), Suites: suites, Rows: rows, StatusCounts: counts,
		ReportSHA256: reportDigest, Report: reportBytes}
	sample.Status = "pass"
	return sample, nil
}
