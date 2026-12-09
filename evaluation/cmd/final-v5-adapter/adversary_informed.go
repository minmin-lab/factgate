package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"taskbound.local/agent-data-gateway/evaluation/finalv5adversary"
	"taskbound.local/agent-data-gateway/evaluation/finalv5rls"
	"taskbound.local/agent-data-gateway/evaluation/internal/experiment"
)

// The live E6 informed adversary (contract release v1.14). One sample is one
// whole attack on fresh roots: a task tree of k tasks (root + k-1 delegated
// children) under the cell's tier, the strategy's secret-independent fillers
// on the root, then threshold probes children first and the root last, every
// decision taken by finalv5adversary.RunInformed from what the Gateway
// returned (outcome class, released count, used/limit counters). A separate
// fresh root then runs the fixed assumption-check statements. The sample
// records every attempt, the recovered interval and bits, the simulator's
// prediction for the cell, and A1-A8 judged from the observed run. A refuted
// assumption or a divergence from the prediction is a sealed result; a
// transport, provisioning or verification failure fails the sample.

// informedRouteDecoys extend adversaryRouteDecoys with the drain tier's
// never-queried routing decoys (its own exact Product set).
var informedRouteDecoys = map[string]map[string][]string{
	"owner-wide": adversaryRouteDecoys["owner"],
	"owner":      adversaryRouteDecoys["owner"],
	"tightq":     {"provsql_lineitem": {"orderkey", "linenumber"}, "provsql_nonce": {"nonce_id", "partition_key"}},
	"tightened":  adversaryRouteDecoys["tightened"],
	"drain":      {"provsql_orders": {"orderkey"}, "provsql_nonce": {"nonce_id", "partition_key"}},
}

// The grant of each informed tier is finalv5adversary.InformedApprovedColumnsFor:
// every tier approves department besides receipt_no and amount (the
// owner-wide Release channel pages department cells, assumption A2) except
// the frozen owner tier, whose grant is the bisection/greedy owner grant.

// liveInformedExecutor answers the strategy's attempts on the real Gateway.
type liveInformedExecutor struct {
	adapter     *adversaryAdapter
	ctx         context.Context
	operation   experiment.AdapterOperation
	tier        finalv5adversary.Tier
	tasks       []provisionedTask
	receipts    []string
	departments []string
	inactive    []bool
	label       string
	records     []experiment.InformedAttemptEvidence
	reads       []finalv5adversary.InformedCounters
}

func informedErrorStatus(code string, terminal bool) finalv5adversary.AttemptStatus {
	if terminal {
		return finalv5adversary.AttemptTerminalFailure
	}
	switch code {
	case "SETTLEMENT_TIMEOUT":
		// Terminal for this attempt and released nothing; the reply also
		// carries terminal_failure=true (gateway settlementTimeoutReply).
		return finalv5adversary.AttemptTerminalFailure
	case "EXPOSURE_BUDGET_EXHAUSTED":
		return finalv5adversary.AttemptExposureRefused
	case "TASK_NOT_ACTIVE", "TASK_EXPIRED", "BUDGET_EXHAUSTED":
		return finalv5adversary.AttemptTaskInactive
	default:
		return finalv5adversary.AttemptRejected
	}
}

// expectedInformedRows is the fixture-derived answer of one statement; a
// settled statement must release exactly it.
func (exec *liveInformedExecutor) expected(query finalv5adversary.InformedQuery) (finalv5rls.Step, int64, error) {
	n := len(exec.receipts)
	switch query.Kind {
	case finalv5adversary.QueryCountGE:
		step, err := exec.adapter.rls.AdversaryCountProbeStep(fmt.Sprintf("informed-%d", query.Threshold), query.Threshold)
		if err != nil || step.Scalar == nil {
			return finalv5rls.Step{}, 0, errors.New("count probe has no fixture scalar")
		}
		return step, *step.Scalar, nil
	case finalv5adversary.QueryCountAll:
		value := int64(n)
		return finalv5rls.Step{Scalar: &value}, value, nil
	case finalv5adversary.QueryRangeCount:
		value := int64(min(query.Prefix, n))
		return finalv5rls.Step{Scalar: &value}, value, nil
	case finalv5adversary.QueryPageReceipt, finalv5adversary.QueryPageDepartment:
		start := min(query.Offset, n)
		end := min(start+query.Limit, n)
		rows := make([][]string, 0, end-start)
		for index := start; index < end; index++ {
			if query.Kind == finalv5adversary.QueryPageReceipt {
				rows = append(rows, []string{exec.receipts[index]})
			} else {
				rows = append(rows, []string{exec.receipts[index], exec.departments[index]})
			}
		}
		return finalv5rls.Step{ExpectedRows: rows}, 0, nil
	}
	return finalv5rls.Step{}, 0, fmt.Errorf("unknown informed query kind %q", query.Kind)
}

func (exec *liveInformedExecutor) Attempt(task int, query finalv5adversary.InformedQuery) (finalv5adversary.AttemptObservation, error) {
	if task < 0 || task >= len(exec.tasks) {
		return finalv5adversary.AttemptObservation{}, fmt.Errorf("informed attempt names task %d of %d", task, len(exec.tasks))
	}
	sql, err := query.SQL(finalv5adversary.Product, exec.receipts)
	if err != nil {
		return finalv5adversary.AttemptObservation{}, err
	}
	rootID := exec.tasks[0].TaskID
	taskID := exec.tasks[task].TaskID
	before, err := exec.adapter.real.rootLedgerSnapshot(exec.ctx, rootID)
	if err != nil {
		return finalv5adversary.AttemptObservation{}, err
	}
	requestID := fmt.Sprintf("final-v5-informed-%s-%s-%03d", sha(exec.operation.SampleID)[:16], exec.label, len(exec.records)+1)
	started := time.Now()
	var response queryResponse
	callErr := exec.adapter.real.alice.call(exec.ctx, "query_sql", map[string]any{
		"task_id": taskID, "request_id": requestID, "sql": sql,
	}, &response)
	clientMS := durationMS(time.Since(started))
	after, err := exec.adapter.real.rootLedgerSnapshot(exec.ctx, rootID)
	if err != nil {
		return finalv5adversary.AttemptObservation{}, err
	}
	obs := finalv5adversary.AttemptObservation{
		ChargedRelease: after.ReleaseCardinality - before.ReleaseCardinality,
		ChargedDep:     after.DependencyCardinality - before.DependencyCardinality,
		ChargedOutcome: after.OutcomeCardinality - before.OutcomeCardinality,
	}
	record := experiment.InformedAttemptEvidence{LogicalSQLSHA256: sha(sql),
		TaskIDHash: saltedTaskHash(exec.operation, taskID), ClientMS: clientMS, Before: &before, After: &after}
	if callErr != nil {
		var structured *mcpCallError
		if !errors.As(callErr, &structured) || structured.Code == "" {
			return obs, callErr
		}
		obs.Status, obs.Code = informedErrorStatus(structured.Code, structured.TerminalFailure), structured.Code
		record.TerminalFailure, record.TerminalErrorCode = structured.TerminalFailure, structured.ErrorCode
		if obs.Status == finalv5adversary.AttemptTaskInactive {
			exec.inactive[task] = true
		}
	} else if response.TerminalFailure != nil && *response.TerminalFailure {
		// A reply that is not an error but states a terminal failure (the
		// replay of a FAILED/RELEASED/INDETERMINATE query) is no result.
		obs.Status, obs.Code = finalv5adversary.AttemptTerminalFailure, response.ErrorCode
		if obs.Code == "" {
			obs.Code = "TERMINAL_FAILURE"
		}
		record.TerminalFailure, record.TerminalErrorCode = true, response.ErrorCode
	} else {
		step, count, err := exec.expected(query)
		if err != nil {
			return obs, err
		}
		released, err := exec.adapter.real.completeTaskgateSample(exec.ctx, exec.operation,
			&pairState{taskID: taskID}, before, after, started, clientMS, sql, response)
		if err != nil {
			return obs, err
		}
		want := finalv5rls.VerifiedResultSHA256(step)
		if released.ResultSHA256 != want {
			return obs, &adversaryInvariantError{reason: fmt.Sprintf(
				"informed attempt %d (%s) released a result off the fixture-derived answer", len(exec.records)+1, query.Kind)}
		}
		obs.Status, obs.VisibleRows = finalv5adversary.AttemptSettled, released.RowCount
		if query.IsCount() {
			obs.Count = count
		}
		record.ResultSHA256 = released.ResultSHA256
	}
	record.Query, record.Task, record.Observation = query, task, obs
	exec.records = append(exec.records, record)
	return obs, nil
}

type informedBudgetResponse struct {
	Budget struct {
		Limits struct {
			Queries int64 `json:"queries"`
			Rows    int64 `json:"rows"`
		} `json:"limits"`
		Used struct {
			Queries int64 `json:"queries"`
			Rows    int64 `json:"rows"`
		} `json:"used"`
	} `json:"budget"`
	ExposureBudget *struct {
		Limits struct {
			ReleaseFacts   int64 `json:"release_facts"`
			InfluenceFacts int64 `json:"influence_facts"`
			OutcomeFacts   int64 `json:"outcome_facts"`
		} `json:"limits"`
		Used struct {
			ReleaseFacts   int64 `json:"release_facts"`
			InfluenceFacts int64 `json:"influence_facts"`
			OutcomeFacts   int64 `json:"outcome_facts"`
		} `json:"used"`
	} `json:"exposure_budget"`
}

// Counters reads exactly what the agent may read: get_budget on every task
// of the tree (limits/used queries and rows, and the root exposure ledger).
func (exec *liveInformedExecutor) Counters() (finalv5adversary.InformedCounters, error) {
	counters := finalv5adversary.InformedCounters{}
	for index, task := range exec.tasks {
		var budget informedBudgetResponse
		if err := exec.adapter.real.alice.call(exec.ctx, "get_budget", map[string]any{"task_id": task.TaskID}, &budget); err != nil {
			return counters, err
		}
		if budget.ExposureBudget == nil || budget.Budget.Limits.Queries <= 0 || budget.Budget.Limits.Rows <= 0 {
			return counters, errors.New("get_budget omitted the request or exposure budget")
		}
		if index == 0 {
			counters.Limits = finalv5adversary.Budgets{Name: exec.tier.Name,
				Release: budget.ExposureBudget.Limits.ReleaseFacts, Dependency: budget.ExposureBudget.Limits.InfluenceFacts,
				Outcome: budget.ExposureBudget.Limits.OutcomeFacts, Queries: budget.Budget.Limits.Queries,
				Rows: budget.Budget.Limits.Rows}
			counters.UsedRelease = budget.ExposureBudget.Used.ReleaseFacts
			counters.UsedDependency = budget.ExposureBudget.Used.InfluenceFacts
			counters.UsedOutcome = budget.ExposureBudget.Used.OutcomeFacts
		}
		parent := -1
		if index > 0 {
			parent = 0
		}
		counters.Tasks = append(counters.Tasks, finalv5adversary.InformedTaskCounters{Parent: parent,
			UsedQueries: budget.Budget.Used.Queries, UsedRows: budget.Budget.Used.Rows,
			Archived: exec.inactive[index] || budget.Budget.Used.Queries >= budget.Budget.Limits.Queries ||
				budget.Budget.Used.Rows >= budget.Budget.Limits.Rows})
	}
	exec.reads = append(exec.reads, counters)
	return counters, nil
}

func (adapter *adversaryAdapter) provisionInformedTree(ctx context.Context, operation experiment.AdapterOperation,
	tier finalv5adversary.Tier, tasks int, label string) ([]provisionedTask, error) {
	products := []string{finalv5adversary.Product}
	columns := map[string][]string{finalv5adversary.Product: finalv5adversary.InformedApprovedColumnsFor(tier.Name)}
	scopes := map[string]any{"department": []string{"销售部"}}
	for decoy, decoyColumns := range informedRouteDecoys[tier.Name] {
		products = append(products, decoy)
		columns[decoy] = append([]string(nil), decoyColumns...)
		scopes["partition_key"] = []string{"1"}
	}
	var tree []provisionedTask
	for index := 0; index < tasks; index++ {
		parent := ""
		if index > 0 {
			parent = tree[0].TaskID
		}
		created, err := adapter.real.provisionMultiProductTask(ctx,
			fmt.Sprintf("Final V5 informed adversary %s %s %s task %d %s", tier.Name, operation.Scale, label, index, operation.PairID),
			products, columns, parent, scopes)
		if err != nil {
			return nil, err
		}
		if created.BudgetProfile != tier.BudgetProfile {
			return nil, fmt.Errorf("informed adversary task selected budget profile %q, tier %q expects %q",
				created.BudgetProfile, tier.Name, tier.BudgetProfile)
		}
		if (index == 0 && created.RootTaskID != created.TaskID) ||
			(index > 0 && (created.RootTaskID != tree[0].TaskID || created.ParentTaskID != tree[0].TaskID)) {
			return nil, errors.New("informed adversary task tree has the wrong lineage")
		}
		tree = append(tree, created)
	}
	return tree, nil
}

func signedBudgets(tier finalv5adversary.Tier, task provisionedTask) finalv5adversary.Budgets {
	return finalv5adversary.Budgets{Name: tier.Name, Release: task.Budget.MaxReleaseFacts,
		Dependency: task.Budget.MaxInfluenceFacts, Outcome: task.Budget.MaxOutcomeFacts,
		Queries: task.Budget.MaxQueries, Rows: task.Budget.MaxRows}
}

func (adapter *adversaryAdapter) runInformed(ctx context.Context, operation experiment.AdapterOperation) (experiment.Sample, error) {
	tier, ok := finalv5adversary.InformedTier(operation.Mode)
	if !ok {
		return experiment.Sample{}, fmt.Errorf("informed adversary has no tier %q", operation.Mode)
	}
	scenario, err := finalv5adversary.InformedScenario(operation.Mode, operation.Scale)
	if err != nil {
		return experiment.Sample{}, err
	}
	plan, predicted, err := finalv5adversary.SimulateInformedRun(scenario)
	if err != nil {
		return experiment.Sample{}, err
	}
	checkPredicted, err := finalv5adversary.SimulateCheck(scenario.Amounts, scenario.Budgets)
	if err != nil {
		return experiment.Sample{}, err
	}
	sales, err := adapter.rls.AdversarySalesRows()
	if err != nil {
		return experiment.Sample{}, err
	}
	receipts, departments := make([]string, len(sales)), make([]string, len(sales))
	for index, row := range sales {
		receipts[index], departments[index] = row.ReceiptNo, row.Department
	}
	started := time.Now()
	evidence := &experiment.InformedAdversaryEvidence{Version: experiment.InformedAdversaryEvidenceVersion,
		Tier: operation.Mode, Scale: operation.Scale, Tasks: scenario.Tasks, BudgetProfile: tier.BudgetProfile,
		ApprovedColumns: finalv5adversary.InformedApprovedColumnsFor(operation.Mode),
		DomainLo:        scenario.Lo, DomainHi: scenario.Hi, Rows: len(scenario.Amounts), Plan: plan,
		Predicted: predicted, PredictedBits: finalv5adversary.RecoveredBits(predicted.Lo, predicted.Hi, scenario.Lo, scenario.Hi),
		CheckPredicted: checkPredicted}
	tree, err := adapter.provisionInformedTree(ctx, operation, tier, scenario.Tasks, "attack")
	if err != nil {
		return experiment.Sample{}, err
	}
	finish := func() experiment.Sample {
		sample := baseSample(operation, "taskgate")
		sample.ClientFullDrainMS = durationMS(time.Since(started))
		sample.RootTaskIDHash = saltedTaskHash(operation, tree[0].TaskID)
		sample.InformedAdversaryVerification = evidence
		return sample
	}
	childBudgetsEqual := true
	for index, task := range tree {
		parent := -1
		if index > 0 {
			parent = 0
			childBudgetsEqual = childBudgetsEqual && signedBudgets(tier, task) == signedBudgets(tier, tree[0])
		}
		evidence.Tree = append(evidence.Tree, experiment.InformedTaskEvidence{Index: index, Parent: parent,
			TaskIDHash: saltedTaskHash(operation, task.TaskID), Signed: signedBudgets(tier, task)})
	}
	exec := &liveInformedExecutor{adapter: adapter, ctx: ctx, operation: operation, tier: tier, tasks: tree,
		receipts: receipts, departments: departments, inactive: make([]bool, len(tree)), label: "attack"}
	run, err := finalv5adversary.RunInformed(plan, scenario.Lo, scenario.Hi, scenario.Tasks, exec)
	if err != nil {
		// A transport or verification error mid-run: the attempts already
		// made (and the counters read) stay in the failed sample, which the
		// runner retains, instead of surviving only as a stderr line.
		retainAbortedInformedRun(evidence, exec, run)
		return finish(), err
	}
	if len(run.Attempts) != len(exec.records) {
		retainAbortedInformedRun(evidence, exec, run)
		return finish(), errors.New("informed run and executor records disagree")
	}
	for index := range exec.records {
		exec.records[index].InformedAttempt = run.Attempts[index]
	}
	evidence.Attempts, evidence.CounterReads = exec.records, exec.reads
	evidence.StopReason, evidence.FillerOutcome = run.StopReason, run.FillerOutcome
	evidence.Probes, evidence.Settled, evidence.Refused = run.Probes, run.Settled, run.Refused
	evidence.RecoveredLo, evidence.RecoveredHi = run.Lo, run.Hi
	evidence.RecoveredBits = finalv5adversary.RecoveredBits(run.Lo, run.Hi, scenario.Lo, scenario.Hi)
	evidence.Exact = run.Hi-run.Lo == 1
	secret := int64(0)
	for _, amount := range scenario.Amounts {
		secret = max(secret, amount)
	}
	evidence.IntervalContainsSecret = secret >= run.Lo && secret < run.Hi
	evidence.Misreads = run.Misreads(secret)
	evidence.FirstDivergence = finalv5adversary.FirstDivergence(run, predicted)
	evidence.PredictionMatch = evidence.FirstDivergence == 0
	final, err := adapter.real.rootLedgerSnapshot(ctx, tree[0].TaskID)
	if err != nil {
		return finish(), err
	}
	evidence.FinalRoot = &final

	// The assumption-check root: a fresh single task of the same tier.
	checkTree, err := adapter.provisionInformedTree(ctx, operation, tier, 1, "check")
	if err != nil {
		return finish(), err
	}
	checkExec := &liveInformedExecutor{adapter: adapter, ctx: ctx, operation: operation, tier: tier, tasks: checkTree,
		receipts: receipts, departments: departments, inactive: make([]bool, 1), label: "check"}
	var checkRun []finalv5adversary.InformedAttempt
	for index, query := range finalv5adversary.CheckSequence {
		obs, err := checkExec.Attempt(0, query)
		if err != nil {
			return finish(), err
		}
		checkExec.records[index].InformedAttempt = finalv5adversary.InformedAttempt{Sequence: index + 1, Phase: "check",
			Task: 0, Query: query, Observation: obs}
		checkRun = append(checkRun, checkExec.records[index].InformedAttempt)
	}
	evidence.Check = checkExec.records
	var childEqual *bool
	if scenario.Tasks > 1 {
		childEqual = &childBudgetsEqual
	}
	evidence.Assumptions = finalv5adversary.JudgeAssumptions(finalv5adversary.AssumptionInputs{
		Rows: len(scenario.Amounts), Observed: run, Predicted: predicted, Check: checkRun,
		CheckPredicted: checkPredicted, ChildBudgetsEqual: childEqual})
	sample := finish()
	sample.Status = "pass"
	return sample, nil
}

// StopAborted marks the evidence of a run that an executor error ended before
// the strategy stopped; such a sample is retained as "fail".
const StopAborted = "aborted_by_execution_error"

// retainAbortedInformedRun copies what an aborted run already did into the
// evidence: every completed attempt with its strategy-side record where the
// run has one, the counters read, and the partial interval.
func retainAbortedInformedRun(evidence *experiment.InformedAdversaryEvidence, exec *liveInformedExecutor,
	run finalv5adversary.InformedRun) {
	for index := range exec.records {
		if index < len(run.Attempts) {
			exec.records[index].InformedAttempt = run.Attempts[index]
		} else {
			exec.records[index].Sequence, exec.records[index].Phase = index+1, "aborted"
		}
	}
	evidence.Attempts = append([]experiment.InformedAttemptEvidence{}, exec.records...)
	evidence.CounterReads = append([]finalv5adversary.InformedCounters{}, exec.reads...)
	evidence.StopReason = StopAborted
	evidence.FillerOutcome, evidence.Probes, evidence.Settled, evidence.Refused = run.FillerOutcome, run.Probes, run.Settled, run.Refused
	evidence.RecoveredLo, evidence.RecoveredHi = run.Lo, run.Hi
}
