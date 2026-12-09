package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"taskbound.local/agent-data-gateway/evaluation/internal/martstack"
)

type queryResponse struct {
	Status   string  `json:"status"`
	Replay   bool    `json:"idempotent_replay"`
	ResultID string  `json:"result_id"`
	RowCount int64   `json:"row_count"`
	Rows     [][]any `json:"rows"`
	Exposure struct {
		ActualReleaseFacts    int64 `json:"actual_release_facts"`
		ActualInfluenceFacts  int64 `json:"actual_influence_facts"`
		ActualOutcomeFacts    int64 `json:"actual_outcome_facts"`
		ChargedReleaseFacts   int64 `json:"charged_release_facts"`
		ChargedInfluenceFacts int64 `json:"charged_influence_facts"`
		ChargedOutcomeFacts   int64 `json:"charged_outcome_facts"`
	} `json:"exposure"`
}

// query sends one statement under a fresh request id. Only the
// pending-Parquet CONFLICT (the settlement committed, the artifact is still
// being promoted) is retried under the same request id; every other refusal
// -- the generic CONFLICT, SETTLEMENT_TIMEOUT -- is terminal for that request
// id, whose retry would only replay the failure.
func (r *runner) query(ctx context.Context, taskID, sql string) (queryResponse, float64, int, error) {
	client := r.stack.Alice()
	arguments := map[string]any{"task_id": taskID, "request_id": fmt.Sprintf("e5-%s-%06d", r.armID, r.requestNo.Add(1)), "sql": sql}
	var response queryResponse
	started := time.Now()
	err := client.Call(ctx, "query_sql", arguments, &response)
	retries := 0
	for ; retries < 30 && retrySameRequest(err); retries++ {
		time.Sleep(time.Second)
		response = queryResponse{}
		err = client.Call(ctx, "query_sql", arguments, &response)
	}
	return response, float64(time.Since(started).Microseconds()) / 1000, retries, err
}

// resultRows reads a settled result's rows through preview_result, 100 at a
// time (previews are not charged).
func (r *runner) resultRows(ctx context.Context, resultID string) ([][]any, error) {
	var rows [][]any
	offset := int64(0)
	for {
		var page struct {
			Rows       [][]any `json:"rows"`
			HasMore    bool    `json:"has_more"`
			NextOffset int64   `json:"next_offset"`
		}
		if err := r.stack.Alice().Call(ctx, "preview_result", map[string]any{"result_id": resultID, "offset": offset, "limit": 100}, &page); err != nil {
			return nil, fmt.Errorf("preview_result: %w", err)
		}
		rows = append(rows, page.Rows...)
		if !page.HasMore {
			return rows, nil
		}
		offset = page.NextOffset
	}
}

// exposureUsed reads the task's exposure ledger (get_budget).
func (r *runner) exposureUsed(ctx context.Context, taskID string) (facts, error) {
	var answer struct {
		ExposureBudget struct {
			Used struct {
				ReleaseFacts   int64 `json:"release_facts"`
				InfluenceFacts int64 `json:"influence_facts"`
				OutcomeFacts   int64 `json:"outcome_facts"`
			} `json:"used"`
		} `json:"exposure_budget"`
	}
	if err := r.stack.Alice().Call(ctx, "get_budget", map[string]string{"task_id": taskID}, &answer); err != nil {
		return facts{}, err
	}
	used := answer.ExposureBudget.Used
	return facts{used.ReleaseFacts, used.InfluenceFacts, used.OutcomeFacts}, nil
}

// newTask obtains an ACTIVE task over both Products (every field except
// measure_4 of the metrics Product) through request_data_task and the OA.
func (r *runner) newTask(ctx context.Context, objective string) (string, error) {
	var metricsColumns, statusColumns []string
	for _, field := range r.metrics.Fields {
		if field.Name != "measure_4" {
			metricsColumns = append(metricsColumns, field.Name)
		}
	}
	for _, field := range r.status.Fields {
		statusColumns = append(statusColumns, field.Name)
	}
	aliceOA, bobOA := r.stack.OAAccounts()
	created, err := martstack.ProvisionTask(ctx, r.stack.Alice(), aliceOA, bobOA, martstack.TaskRequest{
		Objective: objective, Products: []string{metricsProduct, statusProduct},
		Columns: map[string][]string{metricsProduct: metricsColumns, statusProduct: statusColumns},
		Scopes:  map[string]any{scopeColumn: []string{scopeValue}}})
	return created.TaskID, err
}

// refusalClass sorts a refusal: budget, block-grain rule, authorization,
// fragment limit (the SQL is outside the admitted SQL profile), or the code.
func refusalClass(err error) (string, string, string, string) {
	var structured *martstack.CallError
	if !errors.As(err, &structured) {
		return "error", "", "", martstack.Tail(err.Error(), 600)
	}
	code, reason, message := structured.Code, structured.Reason, structured.Message
	text := strings.ToLower(code + " " + reason + " " + message)
	class := code
	switch {
	case code == "SETTLEMENT_TIMEOUT":
		class = "unsettled"
	case code == "EXPOSURE_BUDGET_EXHAUSTED" || strings.Contains(text, "budget"):
		class = "budget"
	case strings.Contains(text, "per block") || strings.Contains(text, "block") || strings.Contains(text, "按块"):
		class = "block-grain rule"
	case strings.Contains(text, "column") || strings.Contains(text, "field") || strings.Contains(text, "授权") ||
		strings.Contains(text, "字段") || strings.Contains(text, "列") || code == "POLICY_DENIED" || code == "FORBIDDEN":
		class = "authorization"
	case strings.Contains(text, "lower") || strings.Contains(text, "not_allowed") || strings.Contains(text, "unsupported") ||
		strings.Contains(text, "sql") || strings.Contains(text, "aggregate") || strings.Contains(text, "relation"):
		class = "fragment limit"
	}
	return class, code, reason, message
}

// send runs one statement, checks its charge against the independent count
// and, when compare is set, its rows against direct SQL.
func (r *runner) send(ctx context.Context, taskID string, st Statement, l *ledger, compare bool) (*statementRecord, []string, error) {
	entry := &statementRecord{ID: st.ID, Call: st.Call, Family: st.Family, Shape: st.Shape, Negative: st.Negative,
		SQL: st.GatewaySQL()}
	var units []string
	if st.Raw == "" {
		entry.Evidence = st.Evidence()
		var err error
		if units, err = r.counter.Units(ctx, st); err != nil {
			return nil, nil, fmt.Errorf("independent count of %s: %w", st.ID, err)
		}
		entry.MatchedUnits = int64(len(units))
		entry.ExpectedDependency = l.Novel(units, entry.Evidence)
	}
	response, elapsed, retries, err := r.query(ctx, taskID, entry.SQL)
	entry.FirstMS, entry.PendingRetries = elapsed, retries
	if err != nil {
		var structured *martstack.CallError
		if !errors.As(err, &structured) {
			return entry, units, fmt.Errorf("%s: %w", st.ID, err) // transport failure: not a refusal
		}
		entry.RefusalClass, entry.ErrorCode, entry.ErrorReason, entry.ErrorMessage = refusalClass(err)
		return entry, units, nil
	}
	entry.QueryStatus = response.Status
	if response.Status != "COMPLETED" || response.ResultID == "" {
		// Not an error, but not a result either: the replay of a query whose
		// settlement did not complete (e.g. RELEASED or INDETERMINATE after a
		// settlement timeout), or a COMPLETED answer without a result id.
		// Counted as not admitted.
		entry.RefusalClass, entry.ErrorCode = "unsettled", "STATUS_"+response.Status
		entry.ErrorMessage = fmt.Sprintf("query_sql answered without error but with status %q (idempotent_replay=%v) and no result",
			response.Status, response.Replay)
		return entry, units, nil
	}
	entry.Admitted = true
	entry.Charged = facts{response.Exposure.ChargedReleaseFacts, response.Exposure.ChargedInfluenceFacts, response.Exposure.ChargedOutcomeFacts}
	entry.Actual = facts{response.Exposure.ActualReleaseFacts, response.Exposure.ActualInfluenceFacts, response.Exposure.ActualOutcomeFacts}
	gatewayRows := response.Rows
	if compare && response.ResultID != "" {
		var err error
		if gatewayRows, err = r.resultRows(ctx, response.ResultID); err != nil {
			return entry, units, fmt.Errorf("%s: %w", st.ID, err)
		}
	}
	entry.GatewayRows = len(gatewayRows)
	if st.Raw == "" {
		matches := entry.Charged.Dependency == entry.ExpectedDependency
		entry.DependencyMatches = &matches
		l.Record(units, entry.Evidence)
	}
	if compare && st.Raw == "" && st.Limit > 0 && len(st.OrderBy) == 0 {
		entry.Mismatch = "not compared: LIMIT without ORDER BY returns an arbitrary subset"
	} else if compare && st.Raw == "" {
		entry.DirectSQL = st.DirectSQL()
		direct, err := directRows(ctx, r.pool, entry.DirectSQL)
		if err != nil {
			return entry, units, fmt.Errorf("direct SQL of %s: %w", st.ID, err)
		}
		entry.DirectRows = len(direct)
		equal, mismatch := compareRows(gatewayRows, direct, st.Ordered())
		entry.RowsEqual, entry.OrderCompared, entry.Mismatch = &equal, st.Ordered(), mismatch
	}
	return entry, units, nil
}

// admission runs every statement of the shape workload under one task with
// generous budgets.
func (r *runner) admission(ctx context.Context) error {
	taskID, err := r.newTask(ctx, "E5 admission "+r.armID)
	if err != nil {
		return err
	}
	r.rec.Admission.TaskID = taskID
	l := newLedger()
	for _, st := range workload(r.cal) {
		entry, _, err := r.send(ctx, taskID, st, l, true)
		if entry != nil {
			r.rec.Admission.Statements = append(r.rec.Admission.Statements, entry)
		}
		if err != nil {
			return err
		}
		status := "admitted"
		if !entry.Admitted {
			status = "refused[" + entry.RefusalClass + "] " + entry.ErrorCode + " " + martstack.Tail(entry.ErrorMessage, 160)
		} else if entry.RowsEqual != nil && !*entry.RowsEqual {
			status += " ROWS DIFFER: " + entry.Mismatch
		}
		if entry.DependencyMatches != nil && !*entry.DependencyMatches {
			status += fmt.Sprintf(" DEPENDENCY %d != expected %d", entry.Charged.Dependency, entry.ExpectedDependency)
		}
		fmt.Printf("   %-28s %s %s charged %+v rows %d/%d %.0f ms\n", st.ID, st.Shape, status, entry.Charged,
			entry.GatewayRows, entry.DirectRows, entry.FirstMS)
	}
	return nil
}

// budget sweeps the Dependency budget (and, if asked, the Outcome budget)
// over fresh tasks: every legitimate task and every sweep variant at every
// point, each under its own task.
func (r *runner) budget(ctx context.Context) error {
	tasks := append(legitimateTasks(r.cal), sweeps(r.cal, 10)...)
	if r.opts.tasks != "" {
		keep := map[string]bool{}
		for _, id := range strings.Split(r.opts.tasks, ",") {
			keep[strings.TrimSpace(id)] = true
		}
		var selected []Task
		for _, task := range tasks {
			if keep[task.ID] {
				selected = append(selected, task)
			}
		}
		tasks = selected
	}
	var points []*budgetPoint
	for _, fraction := range r.opts.depGrid {
		points = append(points, &budgetPoint{Regime: "dependency", Fraction: fraction,
			Limits: facts{generousRelease, round(fraction * float64(r.rec.MartFacts)), generousOutcome}})
	}
	for _, outcome := range r.opts.outcomeGrid {
		points = append(points, &budgetPoint{Regime: "outcome", Limits: facts{generousRelease, generousDep, int64(outcome)}})
	}
	for _, release := range r.opts.releaseGrid {
		points = append(points, &budgetPoint{Regime: "release", Limits: facts{int64(release), generousDep, generousOutcome}})
	}
	for index, point := range points {
		label := fmt.Sprintf("budget-%02d-%s", index+1, point.Regime)
		fmt.Printf("== %s %s limits %+v\n", r.armID, label, point.Limits)
		if err := r.startGateway(ctx, label, point.Limits); err != nil {
			return err
		}
		r.rec.Budget = append(r.rec.Budget, point)
		results := make([]*taskRecord, len(tasks))
		failures := make([]error, len(tasks))
		slots := make(chan struct{}, max(1, r.opts.parallel))
		var group sync.WaitGroup
		for index, task := range tasks {
			group.Add(1)
			go func() {
				defer group.Done()
				slots <- struct{}{}
				defer func() { <-slots }()
				results[index], failures[index] = r.runTask(ctx, task, point)
			}()
		}
		group.Wait()
		for index, task := range tasks {
			result, err := results[index], failures[index]
			if result != nil {
				point.Tasks = append(point.Tasks, result)
			}
			if err != nil {
				return fmt.Errorf("%s %s: %w", label, task.ID, err)
			}
			if task.Kind == "legitimate" {
				point.LegitTotal++
				if result.Completed {
					point.Legitimate++
				}
			}
			fmt.Printf("   %-4s completed=%v admitted=%d refused=%d charged %+v need %d coverage %.4f/%.4f checks %v/%v/%v\n",
				task.ID, result.Completed, result.Admitted, result.Refused, result.Charged, result.NeedDependency,
				result.CoverageAtRefusal, result.CoverageAtEnd, result.ChargesMatch, result.PredictionsMatch, result.RefusalsLeaveLedger)
		}
		fmt.Printf("   legitimate completed %d/%d\n", point.Legitimate, point.LegitTotal)
	}
	return nil
}

// need is a task's independent requirement with an unlimited budget.
func (r *runner) need(ctx context.Context, task Task) (int64, int64, error) {
	l := newLedger()
	for _, st := range task.Statements {
		units, err := r.counter.Units(ctx, st)
		if err != nil {
			return 0, 0, err
		}
		l.Record(units, st.Evidence())
	}
	factsNeeded, metricsUnits := l.Total(metricsProduct)
	return factsNeeded, metricsUnits, nil
}

func (r *runner) runTask(ctx context.Context, task Task, point *budgetPoint) (*taskRecord, error) {
	result := &taskRecord{ID: task.ID, Kind: task.Kind, Description: task.Description, Statements: len(task.Statements),
		ChargesMatch: true, PredictionsMatch: true, RefusalsLeaveLedger: true}
	var err error
	if result.NeedDependency, result.NeedUnits, err = r.need(ctx, task); err != nil {
		return result, err
	}
	if result.TaskID, err = r.newTask(ctx, "E5 budget "+task.ID); err != nil {
		return result, err
	}
	l := newLedger()
	var modelUsed int64
	obtained := map[string]bool{}
	before, err := r.exposureUsed(ctx, result.TaskID)
	if err != nil {
		return result, err
	}
	refusedOnce := false
	streak := 0
	for position, st := range task.Statements {
		// After three refusals in a row, the rest of the sequence is sent only
		// if the independent model predicts that some later statement fits the
		// remaining Dependency budget; otherwise it is recorded as not sent.
		if point.Regime == "dependency" && streak >= 3 && r.allRefused(ctx, task.Statements[position:], l,
			point.Limits.Dependency-modelUsed) {
			result.NotSent = len(task.Statements) - position
			result.NotSentWhy = "independent model predicts every remaining statement exceeds the remaining Dependency budget"
			break
		}
		if point.Regime != "dependency" && streak >= 3 {
			result.NotSent = len(task.Statements) - position
			result.NotSentWhy = "stopped after three consecutive refusals (" + point.Regime + " regime; not predicted)"
			break
		}
		entry, units, err := r.send(ctx, result.TaskID, st, l, false)
		if entry != nil {
			result.Detail = append(result.Detail, entry)
		}
		if err != nil {
			return result, err
		}
		after, err := r.exposureUsed(ctx, result.TaskID)
		if err != nil {
			return result, err
		}
		entry.ExposureUsed = &after
		if point.Regime == "dependency" {
			predicted := entry.ExpectedDependency <= point.Limits.Dependency-modelUsed
			entry.PredictedAdmit = &predicted
			if predicted != entry.Admitted {
				result.PredictionsMatch = false
			}
		}
		if entry.Admitted {
			streak = 0
			result.Admitted++
			modelUsed += entry.ExpectedDependency
			result.Charged.Release += entry.Charged.Release
			result.Charged.Dependency += entry.Charged.Dependency
			result.Charged.Outcome += entry.Charged.Outcome
			if entry.DependencyMatches != nil && !*entry.DependencyMatches {
				result.ChargesMatch = false
			}
			if refusedOnce {
				result.AdmittedAfterRefusal++
			}
			if task.Kind == "sweep" {
				for _, unit := range units {
					obtained[unit] = true
				}
			}
		} else {
			streak++
			result.Refused++
			unchanged := after == before
			entry.LedgerUnchanged = &unchanged
			if !unchanged {
				result.RefusalsLeaveLedger = false
			}
			if !refusedOnce {
				refusedOnce = true
				result.FirstRefusal = entry.ID + " (" + entry.RefusalClass + ")"
				result.UnitsAtFirstRefusal = int64(len(obtained))
			}
		}
		before = after
	}
	result.Completed = result.Refused == 0 && result.NotSent == 0
	result.UnitsAtEnd = int64(len(obtained))
	if !refusedOnce {
		result.UnitsAtFirstRefusal = result.UnitsAtEnd
	}
	if r.rec.MetricsUnits > 0 {
		result.CoverageAtRefusal = float64(result.UnitsAtFirstRefusal) / float64(r.rec.MetricsUnits)
		result.CoverageAtEnd = float64(result.UnitsAtEnd) / float64(r.rec.MetricsUnits)
	}
	return result, nil
}

// allRefused: the independent model predicts that every statement of rest,
// sent in order against the current ledger, exceeds remaining (a refused
// statement adds nothing, so each is judged against the same ledger).
func (r *runner) allRefused(ctx context.Context, rest []Statement, l *ledger, remaining int64) bool {
	for _, st := range rest {
		units, err := r.counter.Units(ctx, st)
		if err != nil || l.Novel(units, st.Evidence()) <= remaining {
			return false
		}
	}
	return true
}

// retrySameRequest: the only refusal whose same-request_id retry can still
// return a result is the pending-Parquet CONFLICT. The generic CONFLICT (a
// query settled FAILED, e.g. the Outcome CAS giving up) and SETTLEMENT_TIMEOUT
// leave the request_id terminal: retrying it only replays the failure.
func retrySameRequest(err error) bool { return martstack.IsPendingArtifact(err) }
