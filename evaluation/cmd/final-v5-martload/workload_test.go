package main

import (
	"testing"

	"taskbound.local/agent-data-gateway/evaluation/internal/martstack"
)

// Only the pending-Parquet CONFLICT is retried under the same request_id; a
// terminal failure (generic CONFLICT, SETTLEMENT_TIMEOUT) is not, because the
// retry would replay the failure as a non-error answer without a result.
func TestOnlyPendingParquetIsRetriedUnderTheSameRequest(t *testing.T) {
	cases := []struct {
		err   error
		retry bool
		class string
	}{
		{&martstack.CallError{Code: "CONFLICT", Message: "结果已结算，规范 Parquet 正在恢复；请使用相同 request_id 重试"}, true, ""},
		{&martstack.CallError{Code: "CONFLICT", Message: "结果已结算，规范 Parquet 正在恢复；请稍后重试"}, true, ""},
		{&martstack.CallError{Code: "CONFLICT", Message: "请求与当前状态冲突；请重试或刷新状态"}, false, "CONFLICT"},
		{&martstack.CallError{Code: "SETTLEMENT_TIMEOUT", Message: "查询结算超时：本次尝试已以失败终结，未释放任何结果；该 request_id 只会重放这次失败，请用新的 request_id 重新提交"}, false, "unsettled"},
		{&martstack.CallError{Code: "EXPOSURE_BUDGET_EXHAUSTED", Message: "查询结果会超过根任务的数据暴露预算，因此未释放"}, false, "budget"},
	}
	for _, tc := range cases {
		if got := retrySameRequest(tc.err); got != tc.retry {
			t.Fatalf("%v: retry %v, want %v", tc.err, got, tc.retry)
		}
		if tc.class == "" {
			continue
		}
		if class, _, _, _ := refusalClass(tc.err); class != tc.class {
			t.Fatalf("%v: class %q, want %q", tc.err, class, tc.class)
		}
	}
}
