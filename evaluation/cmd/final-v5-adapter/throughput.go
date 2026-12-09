package main

// throughput is the contract-v1.14 publication experiment that seals the
// P10.B6 successful-throughput pilot (throughput_pilot.go): novel governed
// queries per second on one root head and across independent roots under an
// ample budget, the client tail latency, and how many requests end CONFLICT
// when contenders race for one head.
//
// One sample is one round of one cell (experiment.ThroughputEvidenceVersion
// states the evidence; experiment.ValidateThroughputEvidence states what every
// round asserts). Semantics fixed here, and where they differ from the pilot:
//   - Fresh roots per round. Each round provisions its own K root tasks and N
//     contenders per root through the real request/OA/grant path on the
//     benign-x4 route, so every sample satisfies the framework's fresh-root
//     rule and no round inherits a head, a ledger or a budget from an earlier
//     one. (The pilot provisioned once per cell and ran two rounds on the same
//     roots; its second round started on a non-empty head.)
//   - Release together. All K*N calls wait on one start barrier and are
//     released at once; the round's clock starts at the release and stops
//     when the last call returns. (The pilot started goroutines in a loop.)
//   - disjoint: contender i reads row_id = base+i (one distinct row each);
//     identical: every contender reads row_id = base+1; base = 100 *
//     order_position so no two rounds of a deployment send the same statement.
//     (The pilot offset by round number; the nested overlap is not in v1.14.)
//   - disjoint_retry3: the disjoint round, but a request answered CONFLICT is
//     resubmitted under a fresh request_id up to three times after a 50-150 ms
//     jittered pause, as in the P10-R2.C4b retry pilot; the jitter is seeded
//     from the operation's random seed, not the clock.
//   - CONFLICT is a request whose final attempt returned the public code
//     CONFLICT. Any other refusal, or a call that did not complete, is not a
//     measurement: the sample fails and is retained as a failure.
//   - Quantiles: the round keeps every request; p50/p95 are Type-7 quantiles
//     over the pooled requests of a cell's measured rounds (the pilot reported
//     the median over rounds of per-round quantiles).

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"sync"
	"time"

	"taskbound.local/agent-data-gateway/evaluation/internal/experiment"
)

type throughputAdapter struct {
	real *realAdapter
}

type throughputInvariantError struct{ reason string }

func (err *throughputInvariantError) Error() string { return err.reason }

func newThroughputAdapter(ctx context.Context) (*throughputAdapter, error) {
	real, err := newRealAdapter(ctx)
	if err != nil {
		return nil, err
	}
	return &throughputAdapter{real: real}, nil
}

func (adapter *throughputAdapter) Close() {
	if adapter != nil && adapter.real != nil {
		adapter.real.Close()
	}
}

func validThroughputCell(operation experiment.AdapterOperation) bool {
	if operation.ExperimentID != "throughput" {
		return false
	}
	_, err := experiment.ParseThroughputCell(operation.WorkloadID, operation.Scale, operation.Mode)
	return err == nil
}

// throughputRowBase keeps every round's footprint distinct inside one
// deployment: 100 rows per order position, under the 100,000-row product.
func throughputRowBase(operation experiment.AdapterOperation) (int64, error) {
	base := int64(100) * int64(operation.OrderPosition)
	if operation.OrderPosition < 1 || base+100 > 100_000 {
		return 0, fmt.Errorf("throughput order position %d leaves the 100,000-row product", operation.OrderPosition)
	}
	return base, nil
}

func throughputRoundSQL(overlap string, base int64, contender int) string {
	row := base + int64(contender)
	if overlap == "identical" {
		row = base + 1
	}
	return fmt.Sprintf("SELECT amount FROM %s WHERE row_id = %d", throughputProduct, row)
}

func (adapter *throughputAdapter) Execute(ctx context.Context, operation experiment.AdapterOperation) experiment.Sample {
	if !validThroughputCell(operation) {
		return invalidSample(operation, "unsupported_source_controlled_throughput_cell")
	}
	sample, err := adapter.runRound(ctx, operation)
	if err == nil {
		if validationErr := experiment.ValidateThroughputEvidence(sample); validationErr != nil {
			err = &throughputInvariantError{reason: validationErr.Error()}
		}
	}
	if err == nil {
		return sample
	}
	writeAdapterFailureDiagnostic("throughput", operation, err)
	if sample.SchemaVersion == 0 {
		sample = baseSample(operation, "taskgate")
	}
	sample.Status = "fail"
	var invariant *throughputInvariantError
	if errors.As(err, &invariant) {
		sample.ErrorCode = "throughput_invariant_violation"
		sample.Reason = "a real throughput round completed but broke a round invariant"
	} else {
		sample.ErrorCode = "throughput_real_execution_failure"
		sample.Reason = "a throughput round entered the real backend but did not complete its evidence chain"
	}
	return sample
}

func (adapter *throughputAdapter) runRound(ctx context.Context, operation experiment.AdapterOperation) (experiment.Sample, error) {
	cell, err := experiment.ParseThroughputCell(operation.WorkloadID, operation.Scale, operation.Mode)
	if err != nil {
		return experiment.Sample{}, err
	}
	base, err := throughputRowBase(operation)
	if err != nil {
		return experiment.Sample{}, err
	}
	evidence := &experiment.ThroughputVerificationEvidence{
		Version: experiment.ThroughputEvidenceVersion, Roots: cell.Roots, Width: cell.Width,
		Overlap: cell.Overlap, ClientRetries: cell.ClientRetries, Product: throughputProduct,
		BudgetProfile: benignBudgetProfiles["x4"], RowBase: base,
	}
	label := fmt.Sprintf("%s/%s %s", operation.Scale, operation.Mode, operation.SampleID)
	families := make([]throughputFamily, 0, cell.Roots)
	for root := 1; root <= cell.Roots; root++ {
		family, err := provisionThroughputFamily(ctx, adapter.real, label, root, cell.Width)
		if err != nil {
			return experiment.Sample{}, fmt.Errorf("provision root %d: %w", root, err)
		}
		families = append(families, family)
		evidence.RootTaskIDHashes = append(evidence.RootTaskIDHashes, saltedTaskHash(operation, family.root.TaskID))
	}
	for index, family := range families {
		before, err := adapter.real.rootLedgerSnapshot(ctx, family.root.TaskID)
		if err != nil {
			return experiment.Sample{}, err
		}
		evidence.Ledgers = append(evidence.Ledgers, experiment.ThroughputRootLedger{Root: index + 1, Before: before})
	}
	type call struct {
		root, contender int
		task            provisionedTask
	}
	var calls []call
	for r, family := range families {
		for c, child := range family.children {
			calls = append(calls, call{root: r + 1, contender: c + 1, task: child})
		}
	}
	results := make([]experiment.ThroughputRequestEvidence, len(calls))
	failures := make([]error, len(calls))
	release := make(chan struct{})
	var ready, done sync.WaitGroup
	var launched time.Time
	for i := range calls {
		ready.Add(1)
		done.Add(1)
		go func(i int) {
			defer done.Done()
			c := calls[i]
			sql := throughputRoundSQL(cell.Overlap, base, c.contender)
			baseRequestID := fmt.Sprintf("final-v5-throughput-%s-%d-%03d", sha(operation.SampleID)[:16], c.root, c.contender)
			record := experiment.ThroughputRequestEvidence{Root: c.root, Contender: c.contender,
				RequestIDHash: sha(baseRequestID), LogicalSQLSHA256: sha(sql)}
			rng := rand.New(rand.NewSource(operation.RandomSeed + int64(i)))
			ready.Done()
			<-release
			firstStarted := time.Now()
			record.StartedOffsetMS = durationMS(firstStarted.Sub(launched))
			recovering, recoveryRequestID := false, ""
			for attempt := 1; ; attempt++ {
				record.Attempts = attempt
				// A CONFLICT is settled FAILED under its request_id; a resubmission is
				// a new request and carries a new request_id.
				requestID := baseRequestID
				if attempt > 1 {
					requestID = fmt.Sprintf("%s-a%d", baseRequestID, attempt)
				}
				if recovering {
					// Same request_id: the settlement has committed and only the
					// canonical Parquet is pending; the attempt number does not move.
					attempt--
					requestID = recoveryRequestID
				}
				var response queryResponse
				started := time.Now()
				err := adapter.real.alice.call(ctx, "query_sql", map[string]any{
					"task_id": c.task.TaskID, "request_id": requestID, "sql": sql}, &response)
				record.ClientMS = durationMS(time.Since(started))
				var structured *mcpCallError
				if err != nil && errors.As(err, &structured) && structured.Code == experiment.ThroughputConflictCode &&
					structured.Message == experiment.ThroughputSettledRecoveringMessage {
					if record.RecoveryRetries >= experiment.ThroughputMaxRecoveryRetries {
						record.Outcome, record.Code, record.Message = "refused", structured.Code, structured.Message
						failures[i] = fmt.Errorf("root %d contender %d still recovering after %d same-request retries",
							c.root, c.contender, record.RecoveryRetries)
						break
					}
					record.RecoveryRetries++
					recoveryRequestID = requestID
					recovering = true
					time.Sleep(500 * time.Millisecond)
					continue
				}
				if err != nil && errors.As(err, &structured) && structured.Code == experiment.ThroughputConflictCode {
					if attempt <= cell.ClientRetries {
						record.ConflictAttemptMS = append(record.ConflictAttemptMS, record.ClientMS)
						time.Sleep(throughputBackoff(rng))
						continue
					}
					record.Outcome, record.Code, record.Message = "conflict", structured.Code, structured.Message
					break
				}
				if err != nil {
					if errors.As(err, &structured) {
						record.Outcome, record.Code, record.Message = "refused", structured.Code, structured.Message
						failures[i] = fmt.Errorf("root %d contender %d refused %s: %s", c.root, c.contender, structured.Code, structured.Message)
					} else {
						record.Outcome, record.Code = "error", "HARNESS_ERROR"
						failures[i] = fmt.Errorf("root %d contender %d: %w", c.root, c.contender, err)
					}
					break
				}
				record.Outcome = "settled"
				record.RowCount = response.RowCount
				record.SemanticReplay, record.IdempotentReplay = response.SemanticReplay, response.IdempotentReplay
				record.ChargedRelease = response.Exposure.ChargedReleaseFacts
				record.ChargedDep = response.Exposure.ChargedInfluenceFacts
				record.ChargedOutcome = response.Exposure.ChargedOutcomeFacts
				record.CASAttempts = response.OutcomeRadix.CASAttempts
				record.CASConflicts = response.OutcomeRadix.CASConflicts
				record.CASRetries = response.OutcomeRadix.CASRetries
				record.RootEpoch = response.Exposure.RootEpoch
				break
			}
			record.EndToEndMS = durationMS(time.Since(firstStarted))
			results[i] = record
		}(i)
	}
	ready.Wait()
	launched = time.Now()
	close(release)
	done.Wait()
	evidence.DrainMS = durationMS(time.Since(launched))
	evidence.Requests = results
	for index, family := range families {
		after, err := adapter.real.rootLedgerSnapshot(ctx, family.root.TaskID)
		if err != nil {
			return experiment.Sample{}, err
		}
		evidence.Ledgers[index].After = after
	}
	evidence.Summary = experiment.SummarizeThroughputRound(*evidence)
	sample := baseSample(operation, "taskgate")
	sample.ClientFullDrainMS = evidence.DrainMS
	sample.RootTaskIDHash = evidence.RootTaskIDHashes[0]
	// Per-request charges live in the evidence; the sample-level charged and
	// actual FactSets stay zero because a round has no single FactSet
	// (pilot-throughput-02: the runner refuses charged > actual).
	sample.RowCount = int64(evidence.Summary.Settled)
	sample.ThroughputVerification = evidence
	for _, failure := range failures {
		if failure != nil {
			// Not a measurement: retained as a failed sample with its evidence.
			return sample, failure
		}
	}
	sample.Status = "pass"
	return sample, nil
}
