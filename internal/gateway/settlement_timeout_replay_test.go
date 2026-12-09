package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"taskbound.local/agent-data-gateway/internal/apierr"
	"taskbound.local/agent-data-gateway/internal/control"
	"taskbound.local/agent-data-gateway/internal/mcp"
)

// These tests pin what a client sees when the Control settlement of a query
// does not finish within GATEWAY_SETTLEMENT_TIMEOUT (found in the E5 pilot,
// 2026-12). The first answer is SETTLEMENT_TIMEOUT: a terminal failure that
// released nothing and must be resubmitted under a new request_id (before
// this change it was the generic CONFLICT, which invited a same-id retry).
// The query is settled FAILED with RESULT_FINALIZATION_FAILED, exactly as
// before. An exact retry of the same request_id is still answered WITHOUT a
// tool error, with status FAILED, no rows and no result (that contract does
// not change); it now also says terminal_failure=true and repeats the error
// code at top level. While the settlement is still pending the retry is
// answered, also without an error, with status RESERVED and
// settlement_pending=true.

// slowCompletedSettlement makes the COMPLETED transition of a query sleep
// longer than the (shortened) settlement timeout, so the finalize
// transaction is cancelled by its deadline and rolled back.
func slowCompletedSettlement(t *testing.T, harness *gatewayHarness) {
	t.Helper()
	if _, err := harness.store.DB().ExecContext(context.Background(), `
CREATE FUNCTION slow_completed_settlement_fn() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  PERFORM pg_sleep(2);
  RETURN NEW;
END;
$$;
CREATE TRIGGER slow_completed_settlement
BEFORE UPDATE OF status ON query_records
FOR EACH ROW WHEN (NEW.status = 'COMPLETED')
EXECUTE FUNCTION slow_completed_settlement_fn()`); err != nil {
		t.Fatalf("create slow settlement trigger: %v", err)
	}
}

func waitTerminalQuery(t *testing.T, harness *gatewayHarness, taskID string) control.QueryRecord {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		record := requireSingleQuery(t, harness, taskID)
		if record.Status != control.QueryReserved || time.Now().After(deadline) {
			return record
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestSettlementTimeoutAnswersTerminalFailureAndReplaysFailedWithoutError(t *testing.T) {
	harness := newGatewayHarness(t)
	harness.service.settlementTimeout = 300 * time.Millisecond
	harness.createActiveSummaryTask(t, "task-settlement-timeout")
	slowCompletedSettlement(t, harness)
	arguments := map[string]any{
		"task_id": "task-settlement-timeout", "request_id": "settlement-timeout-1", "sql": testSummarySQL,
	}

	// 1. The first answer says the attempt ended in terminal failure and must be
	// resubmitted under a new request_id.
	_, err := callGatewayTool(harness.service, harness.alice, "query_sql", arguments)
	requireToolCode(t, err, apierr.CodeSettlementTimeout)
	var first *mcp.ToolError
	if !errors.As(err, &first) || first.Details["terminal_failure"] != true ||
		first.Details["resubmit_with_new_request_id"] != true || first.Details["error_code"] != resultFinalizationFailed ||
		first.Details["request_id"] != "settlement-timeout-1" || first.Details["query_id"] == "" {
		t.Fatalf("settlement timeout details = %#v", err)
	}

	// 2. The finalize transaction was rolled back; the failure settlement made
	// the query terminal FAILED and charged the query (B_Q) and its observed
	// usage, nothing COMPLETED.
	record := waitTerminalQuery(t, harness, "task-settlement-timeout")
	if record.Status != control.QueryFailed || record.ErrorCode != resultFinalizationFailed || record.ChargedQueries != 1 ||
		record.ResultSHA256 != "" {
		t.Fatalf("query after settlement timeout = %+v, want FAILED/%s with one charged query and no result hash",
			record, resultFinalizationFailed)
	}

	dumpFailedSettlement(t, harness, record)

	// 3. The exact retry is an idempotent replay of the FAILED record: no tool
	// error, status FAILED, no rows and no result reference. Only the signed
	// receipt carries the failure code.
	replay, err := callGatewayTool(harness.service, harness.alice, "query_sql", arguments)
	if err != nil {
		t.Fatalf("same request_id retry returned an error (%v); today it is answered without one", err)
	}
	if replay["status"] != control.QueryFailed || replay["idempotent_replay"] != true {
		t.Fatalf("replay status = %#v idempotent=%#v, want FAILED replay", replay["status"], replay["idempotent_replay"])
	}
	for _, key := range []string{"rows", "row_count", "result_id", "columns"} {
		if _, present := replay[key]; present {
			t.Fatalf("FAILED replay carries %q: %#v", key, replay[key])
		}
	}
	if replay["terminal_failure"] != true || replay["resubmit_with_new_request_id"] != true ||
		replay["error_code"] != resultFinalizationFailed {
		t.Fatalf("FAILED replay does not state its terminal failure at top level: %#v", replay)
	}
	receipt, ok := replay["receipt"].(map[string]any)
	if !ok || receipt["error_code"] != resultFinalizationFailed || receipt["status"] != string(control.QueryFailed) {
		t.Fatalf("replay receipt = %#v, want status FAILED and error_code %s", replay["receipt"], resultFinalizationFailed)
	}
	if len(harness.connector.requests) != 1 {
		t.Fatalf("connector calls = %d, want 1 (a replay never re-executes)", len(harness.connector.requests))
	}
}

func TestPendingSettlementReplaysReservedWithoutError(t *testing.T) {
	harness := newGatewayHarness(t)
	harness.service.settlementTimeout = 300 * time.Millisecond
	harness.createActiveSummaryTask(t, "task-settlement-pending")
	// Neither the COMPLETED nor the FAILED transition can commit, so the
	// query stays RESERVED and a background settlement retry stays pending.
	if _, err := harness.store.DB().ExecContext(context.Background(), `
CREATE FUNCTION block_query_settlement_fn() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  RAISE EXCEPTION 'blocked query settlement';
END;
$$;
CREATE TRIGGER block_query_settlement
BEFORE UPDATE OF status ON query_records
FOR EACH ROW WHEN (NEW.status IN ('COMPLETED','FAILED'))
EXECUTE FUNCTION block_query_settlement_fn()`); err != nil {
		t.Fatalf("create settlement block trigger: %v", err)
	}
	arguments := map[string]any{
		"task_id": "task-settlement-pending", "request_id": "settlement-pending-1", "sql": testSummarySQL,
	}
	if _, err := callGatewayTool(harness.service, harness.alice, "query_sql", arguments); err == nil {
		t.Fatal("query_sql succeeded despite a blocked settlement")
	}
	replay, err := callGatewayTool(harness.service, harness.alice, "query_sql", arguments)
	if err != nil {
		t.Fatalf("retry of a pending request returned an error (%v); today it is answered without one", err)
	}
	if replay["status"] != control.QueryReserved || replay["idempotent_replay"] != true ||
		replay["terminal_failure"] != false || replay["settlement_pending"] != true {
		t.Fatalf("pending replay = %#v, want status RESERVED, settlement pending, not a terminal failure", replay)
	}
	if _, present := replay["error_code"]; present {
		t.Fatalf("pending replay carries an error_code: %#v", replay)
	}
	if _, present := replay["rows"]; present {
		t.Fatalf("pending replay carries rows: %#v", replay["rows"])
	}
	if _, err := harness.store.DB().ExecContext(context.Background(), `DROP TRIGGER block_query_settlement ON query_records`); err != nil {
		t.Fatalf("drop settlement block trigger: %v", err)
	}
	if record := waitTerminalQuery(t, harness, "task-settlement-pending"); record.Status != control.QueryFailed {
		t.Fatalf("pending query settled %s, want FAILED once the block is lifted", record.Status)
	}
}

// dumpFailedSettlement writes, when SETTLEMENT_TIMEOUT_DUMP names a file, the
// accounting state and the persisted signed receipt of the failed query, so
// the bytes can be compared across Gateway versions (a reply-only change must
// leave them identical).
func dumpFailedSettlement(t *testing.T, harness *gatewayHarness, record control.QueryRecord) {
	t.Helper()
	path := os.Getenv("SETTLEMENT_TIMEOUT_DUMP")
	if path == "" {
		return
	}
	ctx := context.Background()
	evidence, err := harness.store.GetQueryReceipt(ctx, record.ID)
	if err != nil || evidence.Receipt == nil {
		t.Fatalf("read persisted receipt: %v", err)
	}
	budget, err := harness.store.GetBudget(ctx, record.TaskID)
	if err != nil {
		t.Fatalf("read budget: %v", err)
	}
	dump := map[string]any{
		"record": map[string]any{"status": record.Status, "error_code": record.ErrorCode, "result_sha256": record.ResultSHA256,
			"charged_queries": record.ChargedQueries, "charged_rows": record.ChargedRows, "charged_db_ms": record.ChargedDBMS,
			"result_rows": record.ResultRows, "result_db_ms": record.ResultDBMS},
		"budget_usage":      budget.Usage,
		"receipt_version":   evidence.Receipt.Version,
		"receipt_key_id":    evidence.Receipt.GatewayKeyID,
		"receipt_json":      json.RawMessage(evidence.Receipt.ReceiptJSON),
		"receipt_signature": evidence.Receipt.Signature,
	}
	encoded, _ := json.MarshalIndent(dump, "", "  ")
	if err := os.WriteFile(path, encoded, 0o644); err != nil {
		t.Fatalf("write dump: %v", err)
	}
}

// TestSettlementTimeoutReplyKeepsEveryOtherFinalizeError pins what must NOT
// change: only an expired settlement deadline with a certain rollback becomes
// SETTLEMENT_TIMEOUT. The Outcome-set CAS conflict after its bounded retries
// (the CONFLICT the throughput experiment counts) stays the generic CONFLICT
// even when the deadline has passed meanwhile, and so do an ambiguous COMMIT,
// a budget refusal and any other conflict.
func TestSettlementTimeoutReplyKeepsEveryOtherFinalizeError(t *testing.T) {
	expired, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	live, cancelLive := context.WithTimeout(context.Background(), time.Hour)
	defer cancelLive()
	cas := fmt.Errorf("control finalize query: %w", control.ErrOrdinalCASConflict)
	cases := []struct {
		name     string
		ctx      context.Context
		err      error
		wantCode string
	}{
		{"CAS conflict, deadline passed", expired, cas, apierr.CodeConflict},
		{"CAS conflict, deadline not passed", live, cas, apierr.CodeConflict},
		{"generic conflict, deadline not passed", live, fmt.Errorf("x: %w", control.ErrConflict), apierr.CodeConflict},
		{"ambiguous commit, deadline passed", expired, fmt.Errorf("x: %w", control.ErrCommitOutcomeUnknown), apierr.CodeConflict},
		{"budget refusal, deadline passed", expired, fmt.Errorf("x: %w", control.ErrExposureBudgetExhausted), apierr.CodeExposureBudgetExhausted},
		{"generic conflict, deadline passed", expired, fmt.Errorf("x: %w", control.ErrConflict), apierr.CodeSettlementTimeout},
		{"driver deadline error", live, fmt.Errorf("x: %w: %w", control.ErrConflict, context.DeadlineExceeded), apierr.CodeSettlementTimeout},
	}
	for _, tc := range cases {
		reply := toolError(settlementTimeoutReply(tc.ctx, tc.err, "query-1", "request-1", resultFinalizationFailed))
		var structured *mcp.ToolError
		if !errors.As(reply, &structured) || structured.Code != tc.wantCode {
			t.Fatalf("%s: reply %v, want code %s", tc.name, reply, tc.wantCode)
		}
		if tc.wantCode == apierr.CodeConflict && structured.Message != "请求与当前状态冲突；请重试或刷新状态" {
			t.Fatalf("%s: generic CONFLICT wording changed: %q", tc.name, structured.Message)
		}
	}
	if reply := settlementTimeoutReply(expired, nil, "q", "r", ""); reply != nil {
		t.Fatalf("nil error became %v", reply)
	}
}

// TestReplayOutcomeFieldsOnlyForRecordsWithoutResult: the additive replay fields appear
// only on records without a result.
func TestReplayOutcomeFieldsOnlyForRecordsWithoutResult(t *testing.T) {
	for status, want := range map[control.QueryStatus]map[string]any{
		control.QueryFailed:        {"terminal_failure": true, "resubmit_with_new_request_id": true, "error_code": "E"},
		control.QueryReleased:      {"terminal_failure": true, "resubmit_with_new_request_id": true, "error_code": "E"},
		control.QueryIndeterminate: {"terminal_failure": true, "resubmit_with_new_request_id": true, "error_code": "E"},
		control.QueryReserved:      {"terminal_failure": false, "settlement_pending": true},
		control.QueryCompleted:     {},
	} {
		result := map[string]any{}
		addReplayOutcome(result, control.QueryRecord{Status: status, ErrorCode: "E"})
		if fmt.Sprint(result) != fmt.Sprint(want) {
			t.Fatalf("%s: replay fields %v, want %v", status, result, want)
		}
	}
}
