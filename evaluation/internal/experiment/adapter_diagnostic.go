package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"taskbound.local/agent-data-gateway/internal/control"
)

const PreregisteredConcurrencyMissDiagnosticV1Record = "taskgate-preregistered-concurrency-miss-diagnostic-v1"

// ConcurrencyResampleAttemptV1Record names a natural-contention round that was
// drawn again because the contention it exists to measure never happened.
const ConcurrencyResampleAttemptV1Record = "taskgate-concurrency-resample-attempt-v1"

const TaskMigrationWaitDiagnosticV1Record = "taskgate-final-v5-task-migration-wait-diagnostic-v1"

// TaskMigrationWaitDiagnosticV1 is an explicitly versioned private diagnostic
// record. It is deliberately outside Sample v1/v2/v3: historical and current
// publication sample contracts remain byte-compatible while a diagnosis can
// still align every task-state wait with its owning sample.
type TaskMigrationWaitDiagnosticV1 struct {
	SchemaVersion        int     `json:"schema_version"`
	Record               string  `json:"record"`
	CampaignID           string  `json:"campaign_id"`
	DeploymentID         string  `json:"deployment_id"`
	ExperimentID         string  `json:"experiment_id"`
	CellID               string  `json:"cell_id"`
	SampleID             string  `json:"sample_id"`
	OrderPosition        int     `json:"order_position"`
	Warmup               bool    `json:"warmup"`
	TaskOrdinal          int     `json:"task_ordinal"`
	TaskRole             string  `json:"task_role"`
	TaskIDHash           string  `json:"task_id_hash"`
	CallbackTaskIDSHA256 string  `json:"callback_task_id_sha256,omitempty"`
	ExpectedState        string  `json:"expected_state"`
	LastState            string  `json:"last_state"`
	Status               string  `json:"status"`
	ElapsedMS            float64 `json:"elapsed_ms"`
	PollCount            int     `json:"poll_count"`
	LastError            string  `json:"last_error"`
	ObservedAt           string  `json:"observed_at"`
}

func NewTaskMigrationWaitDiagnosticV1(operation AdapterOperation, taskOrdinal int, taskRole, taskID,
	expectedState, lastState, status string, elapsed time.Duration, pollCount int, lastError string,
	observedAt time.Time) TaskMigrationWaitDiagnosticV1 {
	digest := sha256.Sum256([]byte("TASKGATE-FINAL-V5-TASK-MIGRATION-DIAGNOSTIC-V1\x00" +
		operation.CampaignID + "\x00" + operation.DeploymentID + "\x00" + operation.SampleID + "\x00" + taskID))
	return TaskMigrationWaitDiagnosticV1{
		SchemaVersion: 1, Record: TaskMigrationWaitDiagnosticV1Record,
		CampaignID: operation.CampaignID, DeploymentID: operation.DeploymentID,
		ExperimentID: operation.ExperimentID, CellID: operation.CellID, SampleID: operation.SampleID,
		OrderPosition: operation.OrderPosition, Warmup: operation.Warmup,
		TaskOrdinal: taskOrdinal, TaskRole: taskRole, TaskIDHash: hex.EncodeToString(digest[:]),
		CallbackTaskIDSHA256: control.CallbackPhaseTaskIDSHA256(taskID),
		ExpectedState:        expectedState, LastState: lastState, Status: status,
		ElapsedMS: float64(elapsed.Microseconds()) / 1000, PollCount: pollCount,
		LastError: lastError, ObservedAt: observedAt.UTC().Format(time.RFC3339Nano),
	}
}

func (diagnostic TaskMigrationWaitDiagnosticV1) Validate() error {
	validExpected := diagnostic.ExpectedState == "AWAITING_APPROVAL" || diagnostic.ExpectedState == "ACTIVE"
	validStatus := diagnostic.Status == "reached" || diagnostic.Status == "timeout" || diagnostic.Status == "context_cancelled"
	validRole := diagnostic.TaskRole == "root" || diagnostic.TaskRole == "delegated_child"
	_, timestampErr := time.Parse(time.RFC3339Nano, diagnostic.ObservedAt)
	decodedHash, hashErr := hex.DecodeString(diagnostic.TaskIDHash)
	callbackHashValid := diagnostic.CallbackTaskIDSHA256 == ""
	if diagnostic.CallbackTaskIDSHA256 != "" {
		decodedCallbackHash, callbackHashErr := hex.DecodeString(diagnostic.CallbackTaskIDSHA256)
		callbackHashValid = callbackHashErr == nil && len(decodedCallbackHash) == sha256.Size
	}
	if diagnostic.SchemaVersion != 1 || diagnostic.Record != TaskMigrationWaitDiagnosticV1Record ||
		diagnostic.CampaignID == "" || diagnostic.DeploymentID == "" || diagnostic.ExperimentID == "" ||
		diagnostic.CellID == "" || diagnostic.SampleID == "" || diagnostic.OrderPosition < 1 ||
		diagnostic.TaskOrdinal < 1 || !validRole || hashErr != nil || len(decodedHash) != sha256.Size || !callbackHashValid || !validExpected ||
		diagnostic.LastState == "" || !validStatus || diagnostic.ElapsedMS < 0 || diagnostic.PollCount < 1 ||
		strings.TrimSpace(diagnostic.LastError) == "" || timestampErr != nil {
		return errors.New("invalid task migration wait diagnostic")
	}
	if diagnostic.Status == "reached" && diagnostic.LastState != diagnostic.ExpectedState {
		return errors.New("reached task migration diagnostic does not carry the expected state")
	}
	return nil
}

// PreregisteredConcurrencyMissDiagnosticV1 is a private stderr control
// envelope. It keeps the exact Adapter cause in the credential-gated
// diagnostic channel while allowing the Runner to distinguish one validated
// preregistered miss from an ordinary process failure.
type PreregisteredConcurrencyMissDiagnosticV1 struct {
	SchemaVersion int    `json:"schema_version"`
	Record        string `json:"record"`
	ExperimentID  string `json:"experiment_id"`
	CellID        string `json:"cell_id"`
	SampleID      string `json:"sample_id"`
	Cause         string `json:"cause"`
}

func NewPreregisteredConcurrencyMissDiagnosticV1(sample Sample, cause error) PreregisteredConcurrencyMissDiagnosticV1 {
	message := ""
	if cause != nil {
		message = cause.Error()
	}
	return PreregisteredConcurrencyMissDiagnosticV1{
		SchemaVersion: 1,
		Record:        PreregisteredConcurrencyMissDiagnosticV1Record,
		ExperimentID:  sample.ExperimentID,
		CellID:        sample.CellID,
		SampleID:      sample.SampleID,
		Cause:         message,
	}
}

func (diagnostic PreregisteredConcurrencyMissDiagnosticV1) Validate() error {
	if diagnostic.SchemaVersion != 1 || diagnostic.Record != PreregisteredConcurrencyMissDiagnosticV1Record ||
		diagnostic.ExperimentID != "concurrency" || diagnostic.CellID == "" ||
		diagnostic.SampleID == "" || strings.TrimSpace(diagnostic.Cause) == "" {
		return errors.New("invalid preregistered concurrency miss diagnostic")
	}
	return nil
}

// ConcurrencyResampleAttemptV1 discloses one natural-contention round that did
// not realise its condition and was therefore redrawn.
//
// A natural_contention cell offers N-way concurrency and then requires the
// writes to actually collide: the OutcomeRadix must report a CAS conflict. The
// clients do assemble at the barrier every time, but the collision is
// probabilistic, and a round without one measured nothing about contention. It
// is not a draw from the cell at all, so it is discarded and redrawn rather
// than retained -- and every discarded attempt is recorded here so a reader can
// see how often that happened instead of having to take the final samples on
// faith.
//
// Terminal marks the attempt that exhausted the bound: the sample then stays
// invalid and fails loudly rather than being quietly accepted.
type ConcurrencyResampleAttemptV1 struct {
	SchemaVersion int    `json:"schema_version"`
	Record        string `json:"record"`
	ExperimentID  string `json:"experiment_id"`
	CellID        string `json:"cell_id"`
	SampleID      string `json:"sample_id"`
	Attempt       int    `json:"attempt"`
	Terminal      bool   `json:"terminal"`
	Cause         string `json:"cause"`
}

func NewConcurrencyResampleAttemptV1(sample Sample, attempt int, terminal bool, cause error) ConcurrencyResampleAttemptV1 {
	message := ""
	if cause != nil {
		message = cause.Error()
	}
	return ConcurrencyResampleAttemptV1{
		SchemaVersion: 1,
		Record:        ConcurrencyResampleAttemptV1Record,
		ExperimentID:  sample.ExperimentID,
		CellID:        sample.CellID,
		SampleID:      sample.SampleID,
		Attempt:       attempt,
		Terminal:      terminal,
		Cause:         message,
	}
}

func (diagnostic ConcurrencyResampleAttemptV1) Validate() error {
	if diagnostic.SchemaVersion != 1 || diagnostic.Record != ConcurrencyResampleAttemptV1Record ||
		diagnostic.ExperimentID != "concurrency" || diagnostic.CellID == "" ||
		diagnostic.SampleID == "" || diagnostic.Attempt < 1 ||
		strings.TrimSpace(diagnostic.Cause) == "" {
		return errors.New("invalid concurrency resample attempt diagnostic")
	}
	if !strings.HasSuffix(diagnostic.CellID, "/natural_contention") {
		return errors.New("only a natural-contention round may be redrawn")
	}
	return nil
}

// AdapterFailureDiagnosticV1Record names the adapter's account of why one
// requested operation did not pass. It replaces the free-text failure line:
// the runner admits adapter stderr only as versioned records it can attribute,
// and a free-text line made the runner fail the whole process even when the
// failed operation was a warmup, so rule C (AMENDMENT-v1.14, author decision
// 2026-12-02: a failed warmup is recorded and counted, never judged) did not
// hold once an adapter explained its failure (pilot-fill6-06, 2026-12-03:
// one concurrency warmup CONFLICT stopped the launcher).
const AdapterFailureDiagnosticV1Record = "taskgate-final-v5-adapter-failure-diagnostic-v1"

// AdapterFailureDiagnosticV1 is one adapter failure explanation on stderr.
type AdapterFailureDiagnosticV1 struct {
	SchemaVersion int    `json:"schema_version"`
	Record        string `json:"record"`
	ExperimentID  string `json:"experiment_id"`
	CellID        string `json:"cell_id"`
	SampleID      string `json:"sample_id"`
	Warmup        bool   `json:"warmup"`
	Message       string `json:"message"`
}

// NewAdapterFailureDiagnosticV1 builds the record for one requested operation.
func NewAdapterFailureDiagnosticV1(experimentID, cellID, sampleID string, warmup bool, message string) AdapterFailureDiagnosticV1 {
	return AdapterFailureDiagnosticV1{SchemaVersion: 1, Record: AdapterFailureDiagnosticV1Record,
		ExperimentID: experimentID, CellID: cellID, SampleID: sampleID, Warmup: warmup, Message: message}
}

// validateAdapterFailureDiagnostics admits failure explanations only for
// requested operations whose returned outcome did not pass: a diagnostic may
// explain a recorded failure, never accompany a passing measurement.
func validateAdapterFailureDiagnostics(experimentID string, operations []AdapterOperation, samples []*Sample, payload []byte) error {
	index := make(map[string]int, len(operations))
	for i, operation := range operations {
		index[operation.SampleID] = i
	}
	for _, line := range strings.Split(strings.TrimRight(string(payload), "\n"), "\n") {
		var diagnostic AdapterFailureDiagnosticV1
		if err := StrictJSON([]byte(line), &diagnostic); err != nil {
			return err
		}
		i, requested := index[diagnostic.SampleID]
		if diagnostic.SchemaVersion != 1 || diagnostic.Record != AdapterFailureDiagnosticV1Record || !requested ||
			diagnostic.ExperimentID != experimentID || operations[i].ExperimentID != experimentID ||
			diagnostic.CellID != operations[i].CellID || diagnostic.Warmup != operations[i].Warmup ||
			strings.TrimSpace(diagnostic.Message) == "" {
			return errors.New("adapter failure diagnostic differs from its requested operation")
		}
		if samples[i] == nil || samples[i].Status == "pass" {
			return errors.New("adapter failure diagnostic names an operation that did not fail")
		}
	}
	return nil
}
