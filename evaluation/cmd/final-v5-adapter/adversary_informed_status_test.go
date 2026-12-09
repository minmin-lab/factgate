package main

import (
	"encoding/json"
	"errors"
	"testing"

	"taskbound.local/agent-data-gateway/evaluation/finalv5adversary"
	"taskbound.local/agent-data-gateway/evaluation/internal/experiment"
)

// A settlement that did not complete is neither a settled probe (it released
// nothing, so it says nothing about emptiness) nor an exposure refusal (no
// budget verdict was formed). SETTLEMENT_TIMEOUT, or any error flagged
// terminal_failure, is classified explicitly as a terminal failure of that
// attempt; it stops the informed run and refutes A5. Other codes (the
// generic CONFLICT of older Gateways) stay rejected.
func TestInformedErrorStatusKeepsUnsettledAttemptsOutOfTheBits(t *testing.T) {
	for _, tc := range []struct {
		code     string
		terminal bool
		want     finalv5adversary.AttemptStatus
	}{
		{"SETTLEMENT_TIMEOUT", true, finalv5adversary.AttemptTerminalFailure},
		{"SETTLEMENT_TIMEOUT", false, finalv5adversary.AttemptTerminalFailure},
		{"CONFLICT", true, finalv5adversary.AttemptTerminalFailure},
		{"CONFLICT", false, finalv5adversary.AttemptRejected},
		{"EXPOSURE_BUDGET_EXHAUSTED", false, finalv5adversary.AttemptExposureRefused},
		{"TASK_NOT_ACTIVE", false, finalv5adversary.AttemptTaskInactive},
	} {
		if got := informedErrorStatus(tc.code, tc.terminal); got != tc.want {
			t.Fatalf("%s/%v: status %q, want %q", tc.code, tc.terminal, got, tc.want)
		}
	}
}

// The Gateway's SETTLEMENT_TIMEOUT error body carries terminal_failure and
// error_code (internal/gateway/query.go settlementTimeoutReply, flattened
// into the error object by internal/mcp/server.go); the client keeps both.
func TestMCPErrorKeepsTerminalFailureDetails(t *testing.T) {
	body := `{"trace_id":"t","error":{"code":"SETTLEMENT_TIMEOUT","message":"m","terminal_failure":true,` +
		`"resubmit_with_new_request_id":true,"error_code":"SETTLEMENT_TIMEOUT","query_id":"q","request_id":"r"}}`
	var structured struct {
		Error struct {
			Code            string `json:"code"`
			TerminalFailure bool   `json:"terminal_failure"`
			ErrorCode       string `json:"error_code"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &structured); err != nil || !structured.Error.TerminalFailure ||
		structured.Error.ErrorCode != "SETTLEMENT_TIMEOUT" {
		t.Fatalf("decode: %v %+v", err, structured)
	}
	var replay queryResponse
	if err := json.Unmarshal([]byte(`{"status":"FAILED","terminal_failure":true,"error_code":"X"}`), &replay); err != nil ||
		replay.TerminalFailure == nil || !*replay.TerminalFailure || replay.ErrorCode != "X" {
		t.Fatalf("replay decode: %v %+v", err, replay)
	}
}

// An executor error mid-run keeps the attempts already made in the failed
// sample: the runner retains a fail sample whole.
func TestAbortedInformedRunKeepsItsAttempts(t *testing.T) {
	scenario, err := finalv5adversary.InformedScenario("drain", "k1")
	if err != nil {
		t.Fatal(err)
	}
	plan, _, err := finalv5adversary.SimulateInformedRun(scenario)
	if err != nil {
		t.Fatal(err)
	}
	model := finalv5adversary.NewModelExecutor(scenario)
	exec := &liveInformedExecutor{}
	failing := &abortingExecutor{inner: model, after: 5, exec: exec}
	run, runErr := finalv5adversary.RunInformed(plan, scenario.Lo, scenario.Hi, scenario.Tasks, failing)
	if runErr == nil {
		t.Fatal("the executor error must end the run")
	}
	evidence := &experiment.InformedAdversaryEvidence{}
	retainAbortedInformedRun(evidence, exec, run)
	if len(evidence.Attempts) != 5 || evidence.StopReason != StopAborted || len(evidence.CounterReads) == 0 {
		t.Fatalf("aborted evidence: %d attempts, stop %q, %d reads", len(evidence.Attempts), evidence.StopReason, len(evidence.CounterReads))
	}
	for index, attempt := range evidence.Attempts {
		if attempt.Sequence != index+1 || attempt.Phase == "" {
			t.Fatalf("attempt %d lost its strategy record: %+v", index+1, attempt.InformedAttempt)
		}
	}
	operation := experiment.AdapterOperation{SchemaVersion: 1, CampaignClass: "pilot", CampaignID: "c", DeploymentID: "d",
		ExperimentID: "adversary", CellID: "adversary-informed-v1/k1/drain", SampleID: "s", Iteration: 1, ProcessReplicate: 1,
		OrderPosition: 1, RandomSeed: 1, PairID: "p", PairedSystemOrder: "drain", RootGroupID: "drain",
		WorkloadID: finalv5adversary.InformedWorkloadID, Scale: "k1", Mode: "drain"}
	sample := baseSample(operation, "taskgate")
	sample.InformedAdversaryVerification = evidence
	failed := failedAdversarySample(operation, sample, errors.New("transport"))
	if failed.Status != "fail" || failed.InformedAdversaryVerification == nil ||
		len(failed.InformedAdversaryVerification.Attempts) != 5 {
		t.Fatal("the failed sample dropped the aborted run")
	}
	if err := experiment.NewProfileCampaignSampleV1("pilot", failed).Validate(); err != nil {
		t.Fatalf("the runner would not retain the failed sample: %v", err)
	}
}

// abortingExecutor answers from the model and records like the live
// executor, then fails with a transport-like error.
type abortingExecutor struct {
	inner finalv5adversary.InformedExecutor
	after int
	exec  *liveInformedExecutor
}

func (a *abortingExecutor) Attempt(task int, query finalv5adversary.InformedQuery) (finalv5adversary.AttemptObservation, error) {
	if len(a.exec.records) == a.after {
		return finalv5adversary.AttemptObservation{}, errors.New("connection reset")
	}
	obs, err := a.inner.Attempt(task, query)
	a.exec.records = append(a.exec.records, experiment.InformedAttemptEvidence{LogicalSQLSHA256: "sql", TaskIDHash: "task", ClientMS: 1})
	return obs, err
}

func (a *abortingExecutor) Counters() (finalv5adversary.InformedCounters, error) {
	c, err := a.inner.Counters()
	a.exec.reads = append(a.exec.reads, c)
	return c, err
}
