package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"taskbound.local/agent-data-gateway/evaluation/internal/finalv5mart"
	"taskbound.local/agent-data-gateway/evaluation/internal/martstack"
)

type queryResponse struct {
	RowCount       int64              `json:"row_count"`
	PipelineMS     map[string]float64 `json:"pipeline_ms"`
	SemanticReplay bool               `json:"semantic_replay"`
	Exposure       struct {
		ActualReleaseFacts    int64 `json:"actual_release_facts"`
		ActualInfluenceFacts  int64 `json:"actual_influence_facts"`
		ActualOutcomeFacts    int64 `json:"actual_outcome_facts"`
		ChargedReleaseFacts   int64 `json:"charged_release_facts"`
		ChargedInfluenceFacts int64 `json:"charged_influence_facts"`
		ChargedOutcomeFacts   int64 `json:"charged_outcome_facts"`
	} `json:"exposure"`
}

type workloadQuery struct {
	name     string
	sql      string
	months   []string
	evidence []string // columns filtered, grouped or aggregated (C(q))
}

func monthLiteral(index int) string {
	return time.Date(2025, time.January, 1, 0, 0, 0, 0, time.UTC).AddDate(0, index, 0).Format("2006-01-02")
}

// fixedWorkload: one month grouped by region; the same month grouped by
// channel; a trend over min(months, 12) months grouped by month when the data
// has more than one month. Every query carries the mandatory scope predicate.
func fixedWorkload(months int) []workloadQuery {
	scope := fmt.Sprintf("%s = '%s'", finalv5mart.ScopeColumn, finalv5mart.ScopeValue)
	first := monthLiteral(0)
	queries := []workloadQuery{
		{name: "month_by_region", months: []string{first},
			evidence: []string{"department", "order_month", "region", "measure_1"},
			sql: fmt.Sprintf("SELECT region, sum(measure_1) AS total_measure_1 FROM %s WHERE %s AND order_month = '%s' GROUP BY region",
				finalv5mart.Product, scope, first)},
		{name: "month_by_channel", months: []string{first},
			evidence: []string{"department", "order_month", "channel", "measure_1"},
			sql: fmt.Sprintf("SELECT channel, sum(measure_1) AS total_measure_1 FROM %s WHERE %s AND order_month = '%s' GROUP BY channel",
				finalv5mart.Product, scope, first)},
	}
	if months > 1 {
		span := months
		if span > 12 {
			span = 12
		}
		var covered []string
		for index := 0; index < span; index++ {
			covered = append(covered, monthLiteral(index))
		}
		queries = append(queries, workloadQuery{name: fmt.Sprintf("trend_%d_months", span), months: covered,
			evidence: []string{"department", "order_month", "measure_1"},
			sql: fmt.Sprintf("SELECT order_month, sum(measure_1) AS total_measure_1 FROM %s WHERE %s AND order_month >= '%s' AND order_month <= '%s' GROUP BY order_month",
				finalv5mart.Product, scope, covered[0], covered[len(covered)-1])})
	}
	return queries
}

func (r *armRun) mcp() *martstack.MCPClient { return r.stack.Alice() }

func (r *armRun) task(ctx context.Context) error {
	started := time.Now()
	columns := make([]string, 0, len(r.spec.Fields))
	for _, field := range r.spec.Fields {
		columns = append(columns, field.Name)
	}
	aliceOA, bobOA := r.stack.OAAccounts()
	created, err := martstack.ProvisionTask(ctx, r.mcp(), aliceOA, bobOA, martstack.TaskRequest{
		Objective: "Final V5 grain " + r.rec.ArmID, Products: []string{finalv5mart.Product},
		Columns: map[string][]string{finalv5mart.Product: columns},
		Scopes:  map[string]any{finalv5mart.ScopeColumn: []string{finalv5mart.ScopeValue}}})
	if err != nil {
		return err
	}
	r.rec.Task = map[string]any{"task_id": created.TaskID, "budget_profile": created.BudgetProfile,
		"budget": created.Budget, "provision_ms": float64(time.Since(started).Microseconds()) / 1000}
	return nil
}

// units counts, per month, the accounting units of the published Product with
// an independent SQL statement on the frozen row copy: rows at row grain,
// distinct block keys at block grain.
func (r *armRun) units(ctx context.Context) (map[string]int64, string, error) {
	scope := fmt.Sprintf("%s = '%s'", finalv5mart.ScopeColumn, finalv5mart.ScopeValue)
	measure := "count(*)"
	if r.arm.Grain == finalv5mart.GrainBlock {
		measure = "count(DISTINCT (" + strings.Join(r.spec.BlockKey, ", ") + "))"
	}
	statement := fmt.Sprintf("SELECT order_month::text, %s FROM %s WHERE %s GROUP BY order_month", measure, finalv5mart.FrozenRelation, scope)
	rows, err := r.pool.Query(ctx, statement)
	if err != nil {
		return nil, statement, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var month string
		var count int64
		if err := rows.Scan(&month, &count); err != nil {
			return nil, statement, err
		}
		out[month] = count
	}
	return out, statement, rows.Err()
}

func (r *armRun) workload(ctx context.Context) error {
	units, unitSQL, err := r.units(ctx)
	if err != nil {
		return fmt.Errorf("independent count: %w", err)
	}
	r.rec.Dataset["independent_unit_sql"] = unitSQL
	client := r.mcp()
	taskID, _ := r.rec.Task["task_id"].(string)
	// covered[month] is the set of (unit, field) facts already in the ledger for
	// every unit of that month; "row" stands for the unit's row fact.
	covered := map[string]map[string]bool{}
	sequence := 0
	call := func(sql string) (queryResponse, float64, error) {
		sequence++
		var response queryResponse
		started := time.Now()
		arguments := map[string]any{"task_id": taskID,
			"request_id": fmt.Sprintf("final-v5-grain-%s-%04d", r.rec.ArmID, sequence), "sql": sql}
		err := client.Call(ctx, "query_sql", arguments, &response)
		// A settled result whose canonical Parquet is still being promoted is
		// answered with CONFLICT and the instruction to retry the same
		// request_id; the retry is idempotent and charges nothing new.
		for attempt := 0; attempt < 30 && martstack.IsPendingArtifact(err); attempt++ {
			r.rec.PendingArtifactRetries++
			time.Sleep(time.Second)
			err = client.Call(ctx, "query_sql", arguments, &response)
		}
		return response, float64(time.Since(started).Microseconds()) / 1000, err
	}
	for _, query := range fixedWorkload(r.arm.Months) {
		entry := &queryRecord{Name: query.name, SQL: query.sql, Months: query.months, EvidenceFields: query.evidence}
		r.rec.Queries = append(r.rec.Queries, entry)
		var terms []string
		for _, month := range query.months {
			if covered[month] == nil {
				covered[month] = map[string]bool{}
			}
			fresh := 0
			for _, field := range append([]string{"row"}, query.evidence...) {
				if !covered[month][field] {
					fresh++
					covered[month][field] = true
				}
			}
			entry.ExpectedDependency += units[month] * int64(fresh)
			terms = append(terms, fmt.Sprintf("%d*%d", units[month], fresh))
		}
		entry.ExpectedFormula = "sum over months of units x new (unit, field) facts: " + strings.Join(terms, " + ")
		response, elapsed, err := call(query.sql)
		entry.FirstMS = elapsed
		if err != nil {
			entry.Error = martstack.Tail(err.Error(), 1500)
			return fmt.Errorf("%s: %w", query.name, err)
		}
		entry.ResultRows, entry.PipelineMS = response.RowCount, response.PipelineMS
		entry.Charged = facts{response.Exposure.ChargedReleaseFacts, response.Exposure.ChargedInfluenceFacts, response.Exposure.ChargedOutcomeFacts}
		entry.Actual = facts{response.Exposure.ActualReleaseFacts, response.Exposure.ActualInfluenceFacts, response.Exposure.ActualOutcomeFacts}
		entry.DependencyMatches = entry.Charged.Dependency == entry.ExpectedDependency
		r.rec.Totals.Release += entry.Charged.Release
		r.rec.Totals.Dependency += entry.Charged.Dependency
		r.rec.Totals.Outcome += entry.Charged.Outcome
		// Exact replay: the same SQL under a new request id. 5 warmups, then
		// up to 30 samples within the replay budget.
		replay := &latency{}
		entry.Replay = replay
		budgetEnd := time.Now().Add(r.opts.replayBudget)
		for index := 0; index < r.opts.warmups+r.opts.samples; index++ {
			if time.Now().After(budgetEnd) {
				replay.Truncated = fmt.Sprintf("replay budget %s reached after %d calls", r.opts.replayBudget, index)
				break
			}
			again, elapsed, err := call(query.sql)
			if err != nil {
				entry.Error = "replay: " + martstack.Tail(err.Error(), 1500)
				return fmt.Errorf("%s replay: %w", query.name, err)
			}
			replay.ChargedTotal.Release += again.Exposure.ChargedReleaseFacts
			replay.ChargedTotal.Dependency += again.Exposure.ChargedInfluenceFacts
			replay.ChargedTotal.Outcome += again.Exposure.ChargedOutcomeFacts
			if index < r.opts.warmups {
				replay.Warmups++
				continue
			}
			replay.Samples++
			replay.MS = append(replay.MS, elapsed)
		}
		summarize(replay)
		fmt.Printf("   %s: first %.0f ms, charged %+v, expected dependency %d, replay p50 %.1f ms (%d samples)\n",
			query.name, entry.FirstMS, entry.Charged, entry.ExpectedDependency, replay.P50MS, replay.Samples)
	}
	rss, hwm, peak := r.gateway.Memory()
	r.rec.Gateway.RSSAfterWorkloadBytes, r.rec.Gateway.PeakRSSAfterWorkload, r.rec.Gateway.CgroupPeakAfterWorkload = rss, hwm, peak
	encoded, _ := json.Marshal(r.rec.Totals)
	fmt.Println("   totals", string(encoded))
	return nil
}

func summarize(values *latency) {
	if len(values.MS) == 0 {
		return
	}
	sorted := append([]float64(nil), values.MS...)
	sort.Float64s(sorted)
	quantile := func(q float64) float64 {
		index := int(math.Ceil(q*float64(len(sorted)))) - 1
		if index < 0 {
			index = 0
		}
		return sorted[index]
	}
	var sum float64
	for _, value := range sorted {
		sum += value
	}
	values.P50MS, values.P95MS, values.MeanMS = quantile(0.5), quantile(0.95), sum/float64(len(sorted))
}
