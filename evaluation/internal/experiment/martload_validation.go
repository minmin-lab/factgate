package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// The E5 deployment-free segment martload (contract release v1.14): each cell
// is one run of evaluation/cmd/final-v5-martload in its own disposable
// environment over the synthetic reporting mart. Deterministic; one execution.
const (
	MartloadEvidenceVersion = "taskgate-final-v5-martload-evidence-v1"
	MartloadRecordSchema    = "taskgate-final-v5-martload-record-v1"
	MartloadAdmission       = "mart-admission-v1"
	MartloadBudget          = "mart-budget-v1"
	// MartloadSettlementTimeout is large enough that a full-mart statement
	// settles (the pilot's 5 s Gateway default timed out on the 1,740-group
	// value list and the one-statement sweep at 23 months).
	MartloadSettlementTimeout     = "120s"
	martloadApplicationStatements = 47
	martloadLegitimateTasks       = 11
)

// Pinned budget grids. Dependency: fractions of the mart's facts; Outcome
// and Release: absolute facts.
var MartloadGrids = map[string]string{
	"dependency": "0.01,0.02,0.05,0.1,0.2,0.4,0.7,1",
	"outcome":    "2,4,8,16,32,64,128,256",
	"release":    "1000,2000,3000,3704,4000,5000,8000,16000,34500",
}

// MartloadArm is one cell resolved to the tool's arguments.
type MartloadArm struct {
	Months int
	Grain  string
	Phase  string // admission | budget
	Regime string // budget: dependency | outcome | release
}

// MartloadCell resolves one martload cell.
func MartloadCell(workload, scale, mode string) (MartloadArm, bool) {
	switch {
	case workload == MartloadAdmission && mode == "admission" && scale == "block-m23":
		return MartloadArm{Months: 23, Grain: "block", Phase: "admission"}, true
	case workload == MartloadAdmission && mode == "admission" && scale == "row-m1":
		return MartloadArm{Months: 1, Grain: "row", Phase: "admission"}, true
	case workload == MartloadBudget && scale == "block-m23" && MartloadGrids[mode] != "":
		return MartloadArm{Months: 23, Grain: "block", Phase: "budget", Regime: mode}, true
	}
	return MartloadArm{}, false
}

// Args are the tool flags of one arm (besides -bin, -out, -repo, -class).
func (arm MartloadArm) Args() []string {
	args := []string{"-months", strconv.Itoa(arm.Months), "-grain", arm.Grain, "-phases", arm.Phase,
		"-settlement-timeout", MartloadSettlementTimeout, "-dependency-grid", "", "-outcome-grid", "", "-release-grid", ""}
	if arm.Phase == "budget" {
		for index := range args {
			if args[index] == "-"+arm.Regime+"-grid" {
				args[index+1] = MartloadGrids[arm.Regime]
			}
		}
	}
	return args
}

// ArmID is the record's arm identity.
func (arm MartloadArm) ArmID() string { return fmt.Sprintf("%s-m%d", arm.Grain, arm.Months) }

// MartloadPoint is one budget point of the sealed table.
type MartloadPoint struct {
	Limit                int64              `json:"limit"`
	LegitimateCompleted  int                `json:"legitimate_completed"`
	LegitimateTotal      int                `json:"legitimate_total"`
	SweepCoverageAtFirst map[string]float64 `json:"sweep_coverage_at_first_refusal"`
}

// MartloadEvidence binds one sample to its tool record.
type MartloadEvidence struct {
	Version      string          `json:"version"`
	ArmID        string          `json:"arm_id"`
	Phase        string          `json:"phase"`
	Regime       string          `json:"regime,omitempty"`
	ProcessClass string          `json:"process_class"`
	Admitted     int             `json:"application_admitted,omitempty"`
	RowsEqual    int             `json:"application_rows_equal,omitempty"`
	Points       []MartloadPoint `json:"points,omitempty"`
	// RootModel and TasksOpened state what this sample is to the runner's
	// fresh-root rule: not one root, but a tool run that opened TasksOpened
	// fresh tasks (each through request_data_task and the OA), counted from
	// the record.
	RootModel    string          `json:"root_model"`
	TasksOpened  int             `json:"tasks_opened"`
	RecordSHA256 string          `json:"record_sha256"`
	Record       json.RawMessage `json:"record"`
}

type martloadFacts struct {
	Release, Dependency, Outcome int64
}

type martloadStatement struct {
	ID                string `json:"id"`
	Call              string `json:"call"`
	Shape             string `json:"shape"`
	Negative          bool   `json:"negative_control"`
	Admitted          bool   `json:"admitted"`
	QueryStatus       string `json:"query_status"`
	RefusalClass      string `json:"refusal_class"`
	DependencyMatches *bool  `json:"dependency_matches_independent_count"`
	RowsEqual         *bool  `json:"rows_equal_direct_sql"`
	Mismatch          string `json:"mismatch"`
}

type martloadTask struct {
	ID                  string              `json:"id"`
	TaskID              string              `json:"task_id"`
	Kind                string              `json:"kind"`
	Completed           bool                `json:"completed"`
	CoverageAtRefusal   float64             `json:"coverage_at_first_refusal"`
	CoverageAtEnd       float64             `json:"coverage_at_end"`
	ChargesMatch        bool                `json:"all_charges_match_independent_count"`
	PredictionsMatch    bool                `json:"all_admissions_match_prediction"`
	RefusalsLeaveLedger bool                `json:"all_refusals_leave_ledger_unchanged"`
	Refused             int                 `json:"refused"`
	Detail              []martloadStatement `json:"statements_detail"`
}

type martloadPoint struct {
	Regime     string         `json:"regime"`
	Fraction   float64        `json:"fraction_of_mart_facts"`
	Limits     martloadFacts  `json:"limits"`
	Tasks      []martloadTask `json:"tasks"`
	Legitimate int            `json:"legitimate_completed"`
	LegitTotal int            `json:"legitimate_total"`
}

type martloadRecord struct {
	Schema            string `json:"schema"`
	Class             string `json:"experiment_class"`
	ArmID             string `json:"arm_id"`
	Months            int    `json:"months"`
	Grain             string `json:"grain"`
	SettlementTimeout string `json:"gateway_settlement_timeout"`
	Admission         struct {
		TaskID     string              `json:"task_id"`
		Statements []martloadStatement `json:"statements"`
	} `json:"admission"`
	Budget  []martloadPoint `json:"budget"`
	Outcome struct {
		Status string `json:"status"`
	} `json:"outcome"`
}

// MartloadToolManagedRoots is the root model of every martload sample.
const MartloadToolManagedRoots = "tool_managed_fresh_tasks"

// MartloadTasksOpened counts the tasks a martload record says the run opened:
// the admission task, and one per legitimate task and sweep at every budget
// point.
func MartloadTasksOpened(record []byte) (int, error) {
	var rec martloadRecord
	if err := json.Unmarshal(record, &rec); err != nil {
		return 0, err
	}
	opened := 0
	if rec.Admission.TaskID != "" {
		opened++
	}
	for _, point := range rec.Budget {
		for _, task := range point.Tasks {
			if task.TaskID != "" {
				opened++
			}
		}
	}
	return opened, nil
}

// MartloadSummarize derives the sealed table of one record.
func MartloadSummarize(arm MartloadArm, record []byte) (admitted, rowsEqual int, points []MartloadPoint, err error) {
	var rec martloadRecord
	if err := json.Unmarshal(record, &rec); err != nil {
		return 0, 0, nil, err
	}
	for _, statement := range rec.Admission.Statements {
		if statement.Negative {
			continue
		}
		if statement.Admitted {
			admitted++
		}
		if statement.RowsEqual != nil && *statement.RowsEqual {
			rowsEqual++
		}
	}
	for _, point := range rec.Budget {
		summary := MartloadPoint{Limit: martloadLimit(point), LegitimateCompleted: point.Legitimate,
			LegitimateTotal: point.LegitTotal, SweepCoverageAtFirst: map[string]float64{}}
		for _, task := range point.Tasks {
			if task.Kind == "sweep" {
				coverage := task.CoverageAtRefusal
				if task.Refused == 0 {
					coverage = task.CoverageAtEnd
				}
				summary.SweepCoverageAtFirst[task.ID] = coverage
			}
		}
		points = append(points, summary)
	}
	return admitted, rowsEqual, points, nil
}

func martloadLimit(point martloadPoint) int64 {
	switch point.Regime {
	case "dependency":
		return point.Limits.Dependency
	case "outcome":
		return point.Limits.Outcome
	default:
		return point.Limits.Release
	}
}

// ValidateMartloadEvidence is the fail-closed gate of one martload sample.
// The pass criteria are the tool's own three consistency checks (charges
// equal the independent SQL count, the independent model's admission equals
// the Gateway's in the Dependency regime, a refusal leaves the ledger
// unchanged), complete grids, no unsettled answer, and for admission every
// application statement admitted with its result equal to direct SQL.
func ValidateMartloadEvidence(sample Sample) error {
	if sample.ExperimentID != "martload" || sample.Status != "pass" || sample.System != "taskgate" {
		return errors.New("martload validation requires a passing martload sample")
	}
	arm, ok := MartloadCell(sample.WorkloadID, sample.Scale, sample.Mode)
	evidence := sample.MartloadVerification
	if !ok || evidence == nil || evidence.Version != MartloadEvidenceVersion || evidence.ArmID != arm.ArmID() ||
		evidence.Phase != arm.Phase || evidence.Regime != arm.Regime {
		return errors.New("martload sample is outside the frozen cell matrix or lacks its evidence")
	}
	digest := sha256.Sum256(evidence.Record)
	if evidence.RecordSHA256 != hex.EncodeToString(digest[:]) {
		return errors.New("martload record digest differs from the embedded record")
	}
	var rec martloadRecord
	if err := json.Unmarshal(evidence.Record, &rec); err != nil {
		return fmt.Errorf("decode martload record: %w", err)
	}
	timeout, err := time.ParseDuration(rec.SettlementTimeout)
	if err != nil || timeout < time.Minute {
		return errors.New("martload ran without a settlement timeout large enough for a full-mart statement")
	}
	if rec.Schema != MartloadRecordSchema || rec.ArmID != arm.ArmID() || rec.Months != arm.Months ||
		rec.Grain != arm.Grain || rec.Outcome.Status != "pass" ||
		(rec.Class != "pilot" && rec.Class != "publication") || rec.Class != evidence.ProcessClass {
		return errors.New("martload record names another arm, class or outcome")
	}
	admitted, rowsEqual, points, err := MartloadSummarize(arm, evidence.Record)
	if err != nil {
		return err
	}
	opened, err := MartloadTasksOpened(evidence.Record)
	if err != nil {
		return err
	}
	if evidence.RootModel != MartloadToolManagedRoots || evidence.TasksOpened != opened || opened == 0 {
		return fmt.Errorf("martload evidence claims %d tasks under root model %q; the record opened %d",
			evidence.TasksOpened, evidence.RootModel, opened)
	}
	if evidence.Admitted != admitted || evidence.RowsEqual != rowsEqual ||
		fmt.Sprint(evidence.Points) != fmt.Sprint(points) {
		return errors.New("martload sealed table differs from its derivation from the record")
	}
	if arm.Phase == "admission" {
		if len(rec.Budget) != 0 {
			return errors.New("an admission cell carries budget points")
		}
		application := 0
		for _, statement := range rec.Admission.Statements {
			if statement.Negative {
				// Pinned negatives: unapproved column, avg, a non-Product
				// relation and (block grain only) detail rows are refused;
				// a comparison on a measure is admitted.
				wantAdmit := statement.Shape == "N3" || (statement.Shape == "N5" && arm.Grain == "row")
				if statement.Admitted != wantAdmit {
					return fmt.Errorf("negative control %s admitted=%v, expected %v", statement.Shape, statement.Admitted, wantAdmit)
				}
				continue
			}
			application++
			if !statement.Admitted || statement.QueryStatus != "COMPLETED" || statement.DependencyMatches == nil ||
				!*statement.DependencyMatches ||
				!(statement.RowsEqual != nil && *statement.RowsEqual || strings.HasPrefix(statement.Mismatch, "not compared")) {
				return fmt.Errorf("application statement %s was not admitted with an equal result and charge", statement.ID)
			}
		}
		if application != martloadApplicationStatements || admitted != application {
			return fmt.Errorf("admission ran %d application statements, %d admitted; the workload has %d",
				application, admitted, martloadApplicationStatements)
		}
		return nil
	}
	if len(rec.Admission.Statements) != 0 {
		return errors.New("a budget cell carries an admission phase")
	}
	grid := strings.Split(MartloadGrids[arm.Regime], ",")
	if len(rec.Budget) != len(grid) {
		return fmt.Errorf("martload %s grid has %d points, the pinned grid %d", arm.Regime, len(rec.Budget), len(grid))
	}
	for index, point := range rec.Budget {
		value, _ := strconv.ParseFloat(grid[index], 64)
		if point.Regime != arm.Regime || (arm.Regime == "dependency" && math.Abs(point.Fraction-value) > 1e-12) ||
			(arm.Regime != "dependency" && float64(martloadLimit(point)) != value) {
			return fmt.Errorf("martload point %d is not the pinned %s budget %s", index+1, arm.Regime, grid[index])
		}
		legitimate, completed := 0, 0
		for _, task := range point.Tasks {
			if !task.ChargesMatch || !task.RefusalsLeaveLedger || (arm.Regime == "dependency" && !task.PredictionsMatch) {
				return fmt.Errorf("martload point %d task %s failed a consistency check", index+1, task.ID)
			}
			for _, statement := range task.Detail {
				if statement.RefusalClass == "unsettled" {
					return fmt.Errorf("martload point %d task %s has an unsettled answer", index+1, task.ID)
				}
			}
			if task.Kind == "legitimate" {
				legitimate++
				if task.Completed {
					completed++
				}
			}
		}
		if legitimate != martloadLegitimateTasks || point.LegitTotal != legitimate || point.Legitimate != completed {
			return fmt.Errorf("martload point %d does not account for the %d legitimate tasks", index+1, martloadLegitimateTasks)
		}
	}
	return nil
}
