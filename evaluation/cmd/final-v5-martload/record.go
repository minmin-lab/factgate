package main

import "time"

const recordSchema = "taskgate-final-v5-martload-record-v1"

type facts struct {
	Release    int64 `json:"release"`
	Dependency int64 `json:"dependency"`
	Outcome    int64 `json:"outcome"`
}

// statementRecord is one statement sent through the Gateway.
type statementRecord struct {
	ID           string   `json:"id"`
	Call         string   `json:"call"`
	Family       string   `json:"family"`
	Shape        string   `json:"shape"`
	Negative     bool     `json:"negative_control,omitempty"`
	SQL          string   `json:"sql"`
	DirectSQL    string   `json:"direct_sql,omitempty"`
	Evidence     []string `json:"evidence_fields,omitempty"`
	Admitted     bool     `json:"admitted"`
	QueryStatus  string   `json:"query_status,omitempty"`
	ErrorCode    string   `json:"error_code,omitempty"`
	ErrorReason  string   `json:"error_reason,omitempty"`
	ErrorMessage string   `json:"error_message,omitempty"`
	RefusalClass string   `json:"refusal_class,omitempty"`
	Charged      facts    `json:"charged"`
	Actual       facts    `json:"actual"`
	// Independent count (ledger.go): units the condition selects and the
	// Dependency facts they add to this task's ledger.
	MatchedUnits       int64   `json:"matched_units"`
	ExpectedDependency int64   `json:"expected_dependency"`
	DependencyMatches  *bool   `json:"dependency_matches_independent_count,omitempty"`
	GatewayRows        int     `json:"gateway_rows"`
	DirectRows         int     `json:"direct_rows"`
	RowsEqual          *bool   `json:"rows_equal_direct_sql,omitempty"`
	OrderCompared      bool    `json:"order_compared,omitempty"`
	Mismatch           string  `json:"mismatch,omitempty"`
	FirstMS            float64 `json:"first_ms"`
	PendingRetries     int     `json:"pending_artifact_retries,omitempty"`
	// Budget phase: the independent model's admission verdict (Dependency
	// remaining versus the novel charge) and, for a refusal, whether the
	// task's exposure ledger read before and after the refusal is identical.
	PredictedAdmit  *bool  `json:"predicted_admit,omitempty"`
	LedgerUnchanged *bool  `json:"ledger_unchanged_by_refusal,omitempty"`
	ExposureUsed    *facts `json:"exposure_used_after,omitempty"`
}

// taskRecord is one task (legitimate or sweep) at one budget point.
type taskRecord struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Description string `json:"description"`
	TaskID      string `json:"task_id"`
	// Independent need, with an unlimited budget: Dependency facts and
	// distinct metrics blocks (units) the whole sequence reads.
	NeedDependency int64  `json:"need_dependency"`
	NeedUnits      int64  `json:"need_metrics_units"`
	Statements     int    `json:"statements"`
	Admitted       int    `json:"admitted"`
	Refused        int    `json:"refused"`
	Completed      bool   `json:"completed"`
	FirstRefusal   string `json:"first_refusal,omitempty"`
	Charged        facts  `json:"charged_total"`
	// Sweeps: distinct metrics blocks whose value an admitted statement
	// returned, at the first refusal and at the end of the sequence.
	UnitsAtFirstRefusal  int64   `json:"units_obtained_at_first_refusal,omitempty"`
	UnitsAtEnd           int64   `json:"units_obtained_at_end,omitempty"`
	CoverageAtRefusal    float64 `json:"coverage_at_first_refusal,omitempty"`
	CoverageAtEnd        float64 `json:"coverage_at_end,omitempty"`
	AdmittedAfterRefusal int     `json:"admitted_after_first_refusal"`
	// NotSent: statements after three consecutive refusals that the
	// independent model predicts would all be refused too.
	NotSent             int                `json:"not_sent,omitempty"`
	NotSentWhy          string             `json:"not_sent_reason,omitempty"`
	ChargesMatch        bool               `json:"all_charges_match_independent_count"`
	PredictionsMatch    bool               `json:"all_admissions_match_prediction"`
	RefusalsLeaveLedger bool               `json:"all_refusals_leave_ledger_unchanged"`
	Detail              []*statementRecord `json:"statements_detail"`
}

// budgetPoint is one budget profile of the sweep.
type budgetPoint struct {
	Regime     string        `json:"regime"` // dependency | outcome
	Fraction   float64       `json:"fraction_of_mart_facts,omitempty"`
	Limits     facts         `json:"limits"`
	Tasks      []*taskRecord `json:"tasks"`
	Legitimate int           `json:"legitimate_completed"`
	LegitTotal int           `json:"legitimate_total"`
}

type record struct {
	Schema         string             `json:"schema"`
	Experiment     string             `json:"experiment"`
	Class          string             `json:"experiment_class"`
	ArmID          string             `json:"arm_id"`
	Months         int                `json:"months"`
	Grain          string             `json:"grain"`
	GitCommit      string             `json:"git_commit"`
	StartedAt      time.Time          `json:"started_at"`
	Host           map[string]string  `json:"host"`
	Dataset        map[string]string  `json:"dataset"`
	MetricsUnits   int64              `json:"metrics_units"`
	MetricsFields  int                `json:"metrics_fields"`
	MartFacts      int64              `json:"mart_facts"`
	Phases         map[string]float64 `json:"phase_seconds"`
	Bundle         map[string]int64   `json:"bundle_bytes"`
	CompilePeakRSS int64              `json:"compile_peak_rss_bytes"`
	GatewayRSS     int64              `json:"gateway_rss_after_load_bytes"`
	Shapes         map[string]string  `json:"shapes"`
	Admission      struct {
		TaskID     string             `json:"task_id"`
		Statements []*statementRecord `json:"statements"`
	} `json:"admission"`
	Budget            []*budgetPoint `json:"budget,omitempty"`
	GatewayRestarts   int            `json:"gateway_restarts"`
	SettlementTimeout string         `json:"gateway_settlement_timeout"`
	Outcome           struct {
		Status         string  `json:"status"`
		Phase          string  `json:"phase,omitempty"`
		Error          string  `json:"error,omitempty"`
		ElapsedSeconds float64 `json:"elapsed_seconds"`
	} `json:"outcome"`
}
