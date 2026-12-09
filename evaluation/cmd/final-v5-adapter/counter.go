package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"taskbound.local/agent-data-gateway/evaluation/finalv5counter"
	"taskbound.local/agent-data-gateway/evaluation/finalv5rls"
	"taskbound.local/agent-data-gateway/evaluation/internal/experiment"
)

// counterAdapter runs the (a) comparator arms: the frozen 100-step adaptive
// trace in a frozen ordering on one fresh root, under one of the four
// a-priori budget profiles. Every step's outcome is pre-derived; the adapter
// records reality and the validator holds it to the table.
type counterAdapter struct {
	real       *realAdapter
	manifest   finalv5counter.Manifest
	steps      []finalv5rls.Step
	legitSteps []finalv5rls.Step
}

type counterInvariantError struct{ reason string }

func (err *counterInvariantError) Error() string { return err.reason }

// counterRouteDecoys differentiate the four arms' exact product sets so each
// can route to its own budget profile; decoy products are approved with their
// entity keys only and never queried.
var counterRouteDecoys = map[string]map[string][]string{
	"exact":   {"provsql_nonce": {"nonce_id", "partition_key"}, "final_v5_attack_expense_detail": {"receipt_no", "amount"}},
	"rows":    {"provsql_nonce": {"nonce_id", "partition_key"}},
	"queries": {"final_v5_attack_expense_detail": {"receipt_no", "amount"}},
	"release": {"final_v5_concurrency_expense_detail": {"receipt_no", "department"}},
}

func newCounterAdapter(ctx context.Context) (*counterAdapter, error) {
	manifest, err := finalv5counter.Load()
	if err != nil {
		return nil, err
	}
	rls, err := finalv5rls.Load()
	if err != nil {
		return nil, err
	}
	steps, err := rls.Trace()
	if err != nil {
		return nil, err
	}
	real, err := newRealAdapter(ctx)
	if err != nil {
		return nil, err
	}
	legitSteps, err := finalv5counter.LegitSteps(rls)
	if err != nil {
		real.Close()
		return nil, err
	}
	return &counterAdapter{real: real, manifest: manifest, steps: steps, legitSteps: legitSteps}, nil
}

func (adapter *counterAdapter) Close() {
	if adapter != nil && adapter.real != nil {
		adapter.real.Close()
	}
}

func validCounterCell(operation experiment.AdapterOperation) bool {
	if operation.ExperimentID == "counter" && operation.WorkloadID == finalv5counter.LegitWorkloadID {
		for _, arm := range finalv5counter.LegitArms {
			if operation.Mode == arm {
				return operation.Scale == finalv5counter.LegitScale
			}
		}
		return false
	}
	if operation.ExperimentID != "counter" || operation.WorkloadID != finalv5counter.WorkloadID {
		return false
	}
	armKnown, orderingKnown := false, false
	for _, arm := range finalv5counter.Arms {
		armKnown = armKnown || operation.Mode == arm
	}
	for _, ordering := range finalv5counter.Orderings {
		orderingKnown = orderingKnown || operation.Scale == ordering
	}
	return armKnown && orderingKnown
}

func (adapter *counterAdapter) Execute(ctx context.Context, operation experiment.AdapterOperation) experiment.Sample {
	if !validCounterCell(operation) {
		return invalidSample(operation, "unsupported_source_controlled_counter_cell")
	}
	sample, err := adapter.runTrace(ctx, operation)
	if err == nil {
		if validationErr := experiment.ValidateCounterEvidence(sample); validationErr != nil {
			err = &counterInvariantError{reason: validationErr.Error()}
		}
	}
	if err == nil {
		return sample
	}
	return failedCounterSample(operation, sample, err)
}

func failedCounterSample(operation experiment.AdapterOperation, sample experiment.Sample, err error) experiment.Sample {
	writeAdapterFailureDiagnostic("counter", operation, err)
	if sample.SchemaVersion == 0 {
		sample = baseSample(operation, "taskgate")
	}
	sample.Status = "fail"
	var invariant *counterInvariantError
	if errors.As(err, &invariant) {
		sample.ErrorCode = "counter_invariant_violation"
		sample.Reason = "a real comparator trace completed off the a-priori outcome table"
	} else {
		sample.ErrorCode = "counter_real_execution_failure"
		sample.Reason = "a frozen comparator cell entered the real backend but did not complete its evidence chain"
	}
	return sample
}

func (adapter *counterAdapter) runTrace(ctx context.Context, operation experiment.AdapterOperation) (experiment.Sample, error) {
	want, err := adapter.manifest.Trace(operation.Mode, operation.Scale)
	steps, corpusID, corpusSHA256 := adapter.steps, finalv5counter.CorpusID, finalv5counter.CorpusSHA256()
	if operation.WorkloadID == finalv5counter.LegitWorkloadID {
		// v1.14 legitimate-task workload: its own frozen statement list on
		// its own fresh root, under the same arm route.
		legit, legitErr := finalv5counter.LoadLegit()
		if legitErr != nil {
			return experiment.Sample{}, legitErr
		}
		want, err = legit.Trace(operation.Mode)
		steps, corpusID, corpusSHA256 = adapter.legitSteps, finalv5counter.LegitCorpusID, finalv5counter.LegitCorpusSHA256()
	}
	if err != nil {
		return experiment.Sample{}, err
	}
	// Approval routes match exact product sets, so each arm requests its
	// decoy-differentiated set; the decoys are never queried.
	products := []string{finalv5counter.Product}
	columns := map[string][]string{finalv5counter.Product: {"receipt_no", "amount"}}
	for decoy, decoyColumns := range counterRouteDecoys[operation.Mode] {
		products = append(products, decoy)
		columns[decoy] = append([]string(nil), decoyColumns...)
	}
	scopes := map[string]any{"department": []string{"销售部"}}
	for _, product := range products {
		if product == "provsql_nonce" {
			// partition_key is a scope only of the provsql decoys; approving
			// it without such a product is an unapproved scope.
			scopes["partition_key"] = []string{"1"}
		}
	}
	created, err := adapter.real.provisionMultiProductTask(ctx,
		fmt.Sprintf("Final V5 counter %s %s %s", operation.Mode, operation.Scale, operation.PairID),
		products, columns, "", scopes)
	if err != nil {
		return experiment.Sample{}, err
	}
	if created.RootTaskID != created.TaskID ||
		created.BudgetProfile != finalv5counter.ArmProfiles[operation.Mode] {
		return experiment.Sample{}, &counterInvariantError{reason: "counter task provisioning selected an unexpected budget profile"}
	}
	evidence := &experiment.CounterVerificationEvidence{
		Version: experiment.CounterEvidenceVersion, CorpusID: corpusID,
		CorpusSHA256: corpusSHA256, Arm: operation.Mode, Ordering: operation.Scale,
		BudgetProfile: finalv5counter.ArmProfiles[operation.Mode],
	}
	started := time.Now()
	finish := func() experiment.Sample {
		sample := baseSample(operation, "taskgate")
		sample.ClientFullDrainMS = durationMS(time.Since(started))
		sample.RootTaskIDHash = saltedTaskHash(operation, created.RootTaskID)
		sample.CounterVerification = evidence
		return sample
	}
	for _, expected := range want.Steps {
		step := steps[expected.SourceIndex-1]
		sql := step.LogicalSQL(finalv5counter.Product)
		before, err := adapter.real.rootLedgerSnapshot(ctx, created.TaskID)
		if err != nil {
			return finish(), err
		}
		requestID := fmt.Sprintf("final-v5-counter-%s-%03d", sha(operation.SampleID)[:16], expected.Position)
		record := experiment.CounterStepEvidence{Position: expected.Position, SourceIndex: expected.SourceIndex,
			StepID: expected.StepID, LogicalSQLSHA256: sha(sql), Before: &before}
		queryStarted := time.Now()
		var response queryResponse
		callErr := adapter.real.alice.call(ctx, "query_sql", map[string]any{
			"task_id": created.TaskID, "request_id": requestID, "sql": sql,
		}, &response)
		record.ClientMS = durationMS(time.Since(queryStarted))
		after, snapshotErr := adapter.real.rootLedgerSnapshot(ctx, created.TaskID)
		if snapshotErr != nil {
			return finish(), snapshotErr
		}
		record.After = &after
		record.ChargedReleaseFacts = after.ReleaseCardinality - before.ReleaseCardinality
		record.ChargedDependencyFacts = after.DependencyCardinality - before.DependencyCardinality
		record.ChargedOutcomeFacts = after.OutcomeCardinality - before.OutcomeCardinality
		if callErr != nil {
			var structured *mcpCallError
			if !errors.As(callErr, &structured) {
				return finish(), callErr
			}
			record.Rejected, record.ObservedErrorCode = true, structured.Code
			evidence.Steps = append(evidence.Steps, record)
			evidence.RefusedSteps++
			if evidence.FirstRefusal == 0 {
				evidence.FirstRefusal = expected.Position
			}
			continue
		}
		released, err := adapter.real.completeTaskgateSample(ctx, operation, &pairState{taskID: created.TaskID},
			before, after, queryStarted, durationMS(time.Since(queryStarted)), sql, response)
		if err != nil {
			return finish(), err
		}
		record.Accepted = true
		record.ReleasedRows = released.RowCount
		evidence.Steps = append(evidence.Steps, record)
		evidence.AcceptedSteps++
	}
	final, err := adapter.real.rootLedgerSnapshot(ctx, created.TaskID)
	if err != nil {
		return finish(), err
	}
	evidence.FinalRoot = &final
	sample := finish()
	sample.Status = "pass"
	return sample, nil
}
