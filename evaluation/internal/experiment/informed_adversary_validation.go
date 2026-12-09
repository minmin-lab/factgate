package experiment

import (
	"errors"
	"fmt"
	"math"
	"reflect"

	"taskbound.local/agent-data-gateway/evaluation/finalv5adversary"
)

// InformedAdversaryEvidenceVersion names the live informed-adversary (E6)
// evidence wire contract.
const InformedAdversaryEvidenceVersion = "taskgate-final-v5-informed-adversary-evidence-v1"

// InformedAttemptEvidence is one live attempt: what was sent, the outcome
// class the Gateway returned, the counters it returned before the decision
// (when the strategy read them), the root-ledger deltas and the latency.
type InformedAttemptEvidence struct {
	finalv5adversary.InformedAttempt
	LogicalSQLSHA256 string              `json:"logical_sql_sha256"`
	TaskIDHash       string              `json:"task_id_hash"`
	ClientMS         float64             `json:"client_ms"`
	ResultSHA256     string              `json:"result_sha256,omitempty"`
	Before           *RootLedgerSnapshot `json:"before"`
	After            *RootLedgerSnapshot `json:"after"`
	// TerminalFailure and TerminalErrorCode repeat the reply's
	// terminal_failure flag and error_code when the Gateway sent them
	// (SETTLEMENT_TIMEOUT details, or a replayed FAILED/RELEASED/INDETERMINATE).
	TerminalFailure   bool   `json:"terminal_failure,omitempty"`
	TerminalErrorCode string `json:"terminal_error_code,omitempty"`
}

// InformedTaskEvidence is one task of the tree with the budget vector the
// Gateway signed for it.
type InformedTaskEvidence struct {
	Index      int                      `json:"index"`
	Parent     int                      `json:"parent"`
	TaskIDHash string                   `json:"task_id_hash"`
	Signed     finalv5adversary.Budgets `json:"signed"`
}

// InformedAdversaryEvidence binds one live informed-adversary sample to its
// cell, the strategy, the simulator's prediction and the eight assumptions.
type InformedAdversaryEvidence struct {
	Version       string `json:"version"`
	Tier          string `json:"tier"`
	Scale         string `json:"scale"`
	Tasks         int    `json:"tasks"`
	BudgetProfile string `json:"budget_profile"`
	// ApprovedColumns is the grant of the attack tasks: department besides
	// receipt_no and amount (owner-wide is wider than the frozen owner cells).
	ApprovedColumns []string                            `json:"approved_columns"`
	DomainLo        int64                               `json:"domain_lo"`
	DomainHi        int64                               `json:"domain_hi"`
	Rows            int                                 `json:"rows"`
	Plan            finalv5adversary.InformedPlan       `json:"plan"`
	Tree            []InformedTaskEvidence              `json:"tree"`
	Attempts        []InformedAttemptEvidence           `json:"attempts"`
	CounterReads    []finalv5adversary.InformedCounters `json:"counter_reads"`
	StopReason      string                              `json:"stop_reason"`
	FillerOutcome   int64                               `json:"filler_outcome"`
	Probes          int                                 `json:"probes"`
	Settled         int                                 `json:"settled"`
	Refused         int                                 `json:"refused"`
	RecoveredLo     int64                               `json:"recovered_lo"`
	RecoveredHi     int64                               `json:"recovered_hi"`
	RecoveredBits   float64                             `json:"recovered_bits"`
	Exact           bool                                `json:"exact"`
	// Secret truth is known to the harness (the fixture), never to the
	// strategy; it only grades the run.
	IntervalContainsSecret bool                                 `json:"interval_contains_secret"`
	Misreads               int                                  `json:"misreads"`
	Predicted              finalv5adversary.InformedRun         `json:"predicted"`
	PredictedBits          float64                              `json:"predicted_bits"`
	PredictionMatch        bool                                 `json:"prediction_match"`
	FirstDivergence        int                                  `json:"first_divergence"`
	Check                  []InformedAttemptEvidence            `json:"check"`
	CheckPredicted         []finalv5adversary.InformedAttempt   `json:"check_predicted"`
	Assumptions            []finalv5adversary.AssumptionVerdict `json:"assumptions"`
	FinalRoot              *RootLedgerSnapshot                  `json:"final_root"`
}

// InformedRunOf rebuilds the strategy-level run from the evidence attempts.
func (evidence InformedAdversaryEvidence) InformedRunOf() finalv5adversary.InformedRun {
	run := finalv5adversary.InformedRun{Attempts: []finalv5adversary.InformedAttempt{},
		FillerOutcome: evidence.FillerOutcome, Probes: evidence.Probes, Settled: evidence.Settled,
		Refused: evidence.Refused, Lo: evidence.RecoveredLo, Hi: evidence.RecoveredHi, StopReason: evidence.StopReason}
	for _, a := range evidence.Attempts {
		run.Attempts = append(run.Attempts, a.InformedAttempt)
	}
	return run
}

func informedAttempts(records []InformedAttemptEvidence) []finalv5adversary.InformedAttempt {
	out := make([]finalv5adversary.InformedAttempt, 0, len(records))
	for _, a := range records {
		out = append(out, a.InformedAttempt)
	}
	return out
}

// ValidInformedAdversaryCell reports whether one cell is a live informed cell.
func ValidInformedAdversaryCell(experimentID, workloadID, scale, mode string) bool {
	if experimentID != "adversary" || workloadID != finalv5adversary.InformedWorkloadID {
		return false
	}
	_, tierOK := finalv5adversary.InformedTier(mode)
	_, scaleOK := finalv5adversary.InformedTasks(scale)
	return tierOK && scaleOK
}

// ValidateInformedAdversaryEvidence is the fail-closed gate of a live
// informed-adversary sample. It does NOT require the run to match the
// simulator: a divergence or a refuted assumption is a sealed result. It
// requires that the recorded run is internally consistent, that the adapter
// followed the strategy (the recorded answers replayed through
// finalv5adversary.RunInformed reproduce every query it sent), that every
// derived field equals its recomputation, and that every refusal is
// uncharged.
func ValidateInformedAdversaryEvidence(sample Sample) error {
	if sample.ExperimentID != "adversary" || sample.Status != "pass" || sample.System != "taskgate" {
		return errors.New("informed adversary validation requires a passing taskgate adversary sample")
	}
	if !ValidInformedAdversaryCell(sample.ExperimentID, sample.WorkloadID, sample.Scale, sample.Mode) {
		return errors.New("informed adversary sample is outside the informed cell family")
	}
	evidence := sample.InformedAdversaryVerification
	if evidence == nil || evidence.Version != InformedAdversaryEvidenceVersion ||
		evidence.Tier != sample.Mode || evidence.Scale != sample.Scale {
		return errors.New("informed adversary evidence is absent or not bound to its cell")
	}
	tier, _ := finalv5adversary.InformedTier(sample.Mode)
	scenario, err := finalv5adversary.InformedScenario(sample.Mode, sample.Scale)
	if err != nil {
		return err
	}
	if fmt.Sprint(evidence.ApprovedColumns) != fmt.Sprint(finalv5adversary.InformedApprovedColumnsFor(sample.Mode)) {
		return errors.New("informed adversary evidence names another grant than its tier approves")
	}
	if evidence.BudgetProfile != tier.BudgetProfile || evidence.Tasks != scenario.Tasks ||
		evidence.DomainLo != scenario.Lo || evidence.DomainHi != scenario.Hi || evidence.Rows != len(scenario.Amounts) {
		return errors.New("informed adversary evidence names another tier, tree, domain or relation")
	}
	plan, predicted, err := finalv5adversary.SimulateInformedRun(scenario)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(evidence.Plan, plan) {
		return errors.New("informed adversary plan differs from the strategy's plan for this cell")
	}
	if len(evidence.Tree) != scenario.Tasks {
		return fmt.Errorf("informed adversary tree has %d tasks, the cell needs %d", len(evidence.Tree), scenario.Tasks)
	}
	childBudgetsEqual := true
	for index, task := range evidence.Tree {
		wantParent := -1
		if index > 0 {
			wantParent = 0
		}
		if task.Index != index || task.Parent != wantParent || task.TaskIDHash == "" {
			return fmt.Errorf("informed adversary tree task %d has the wrong shape", index)
		}
		if task.Signed.Release != tier.MaxRelease || task.Signed.Dependency != tier.MaxDependency ||
			task.Signed.Outcome != tier.MaxOutcome {
			if index == 0 {
				return errors.New("informed adversary root signed another exposure budget than its tier")
			}
			childBudgetsEqual = false
		}
		if index > 0 && (task.Signed.Queries != evidence.Tree[0].Signed.Queries || task.Signed.Rows != evidence.Tree[0].Signed.Rows) {
			childBudgetsEqual = false
		}
	}
	if evidence.Tree[0].Signed.Queries != tier.MaxQueries {
		return errors.New("informed adversary root signed another query budget than its tier")
	}
	// Every attempt: identity, latency, uncharged refusals, charges equal
	// the root-ledger deltas.
	checkAttempt := func(label string, a InformedAttemptEvidence) error {
		if a.LogicalSQLSHA256 == "" || a.TaskIDHash == "" || !(a.ClientMS > 0) || a.Before == nil || a.After == nil {
			return fmt.Errorf("%s lacks its statement, task, latency or ledger snapshots", label)
		}
		obs := a.Observation
		if a.After.ReleaseCardinality-a.Before.ReleaseCardinality != obs.ChargedRelease ||
			a.After.DependencyCardinality-a.Before.DependencyCardinality != obs.ChargedDep ||
			a.After.OutcomeCardinality-a.Before.OutcomeCardinality != obs.ChargedOutcome {
			return fmt.Errorf("%s charges disagree with its root-ledger deltas", label)
		}
		switch obs.Status {
		case finalv5adversary.AttemptSettled:
			if a.ResultSHA256 == "" || obs.Code != "" {
				return fmt.Errorf("%s settled without a verified result", label)
			}
		case finalv5adversary.AttemptExposureRefused:
			if obs.Code != "EXPOSURE_BUDGET_EXHAUSTED" {
				return fmt.Errorf("%s exposure refusal carries code %q", label, obs.Code)
			}
		case finalv5adversary.AttemptTaskInactive, finalv5adversary.AttemptRejected:
			if obs.Code == "" || a.TerminalFailure {
				return fmt.Errorf("%s refusal lacks its code or is a terminal failure", label)
			}
		case finalv5adversary.AttemptTerminalFailure:
			if obs.Code == "" || !a.TerminalFailure && obs.Code != "SETTLEMENT_TIMEOUT" {
				return fmt.Errorf("%s terminal failure lacks its code or its terminal_failure flag", label)
			}
		default:
			return fmt.Errorf("%s has unknown outcome class %q", label, obs.Status)
		}
		if obs.Status != finalv5adversary.AttemptSettled &&
			(obs.ChargedRelease != 0 || obs.ChargedDep != 0 || obs.ChargedOutcome != 0 || obs.Count != 0 || obs.VisibleRows != 0) {
			return fmt.Errorf("%s refusal charged or released something", label)
		}
		return nil
	}
	answers := make([]finalv5adversary.ReplayAnswer, 0, len(evidence.Attempts))
	for index, a := range evidence.Attempts {
		if a.Sequence != index+1 {
			return fmt.Errorf("informed attempt %d is out of sequence", index+1)
		}
		if err := checkAttempt(fmt.Sprintf("informed attempt %d", index+1), a); err != nil {
			return err
		}
		answers = append(answers, finalv5adversary.ReplayAnswer{Task: a.Task, Query: a.Query, Observation: a.Observation})
	}
	replay := &finalv5adversary.ReplayExecutor{Answers: answers, Reads: evidence.CounterReads}
	replayed, err := finalv5adversary.RunInformed(plan, scenario.Lo, scenario.Hi, scenario.Tasks, replay)
	if err != nil {
		return fmt.Errorf("the recorded run does not follow the informed strategy: %w", err)
	}
	if err := replay.Done(); err != nil {
		return fmt.Errorf("the recorded run does not follow the informed strategy: %w", err)
	}
	observed := evidence.InformedRunOf()
	if !reflect.DeepEqual(replayed, observed) {
		return errors.New("the recorded run summary differs from the strategy's replay of its answers")
	}
	for index, read := range evidence.CounterReads {
		if !reflect.DeepEqual(read.Limits, finalv5adversary.Budgets{Name: read.Limits.Name, Release: tier.MaxRelease,
			Dependency: tier.MaxDependency, Outcome: tier.MaxOutcome, Queries: tier.MaxQueries, Rows: read.Limits.Rows}) ||
			len(read.Tasks) != scenario.Tasks {
			return fmt.Errorf("informed counter read %d names other limits or another tree", index+1)
		}
	}
	secret := int64(math.MinInt64)
	for _, amount := range scenario.Amounts {
		secret = max(secret, amount)
	}
	if evidence.RecoveredBits != finalv5adversary.RecoveredBits(observed.Lo, observed.Hi, scenario.Lo, scenario.Hi) ||
		evidence.Exact != (observed.Hi-observed.Lo == 1) ||
		evidence.IntervalContainsSecret != (secret >= observed.Lo && secret < observed.Hi) ||
		evidence.Misreads != observed.Misreads(secret) {
		return errors.New("informed recovery summary differs from its recomputation")
	}
	if !reflect.DeepEqual(evidence.Predicted, predicted) ||
		evidence.PredictedBits != finalv5adversary.RecoveredBits(predicted.Lo, predicted.Hi, scenario.Lo, scenario.Hi) {
		return errors.New("informed prediction differs from the simulator's run of this cell")
	}
	divergence := finalv5adversary.FirstDivergence(observed, predicted)
	if evidence.FirstDivergence != divergence || evidence.PredictionMatch != (divergence == 0) {
		return errors.New("informed prediction comparison differs from its recomputation")
	}
	checkPredicted, err := finalv5adversary.SimulateCheck(scenario.Amounts, scenario.Budgets)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(evidence.CheckPredicted, checkPredicted) || len(evidence.Check) != len(finalv5adversary.CheckSequence) {
		return errors.New("informed assumption-check root differs from its fixed sequence")
	}
	for index, a := range evidence.Check {
		if a.Sequence != index+1 || a.Query != finalv5adversary.CheckSequence[index] || a.Phase != "check" {
			return fmt.Errorf("informed check attempt %d differs from the fixed sequence", index+1)
		}
		if err := checkAttempt(fmt.Sprintf("informed check attempt %d", index+1), a); err != nil {
			return err
		}
	}
	var childEqual *bool
	if scenario.Tasks > 1 {
		childEqual = &childBudgetsEqual
	}
	verdicts := finalv5adversary.JudgeAssumptions(finalv5adversary.AssumptionInputs{Rows: len(scenario.Amounts),
		Observed: observed, Predicted: predicted, Check: informedAttempts(evidence.Check),
		CheckPredicted: checkPredicted, ChildBudgetsEqual: childEqual})
	if !reflect.DeepEqual(evidence.Assumptions, verdicts) {
		return errors.New("informed assumption verdicts differ from their recomputation")
	}
	if evidence.FinalRoot == nil {
		return errors.New("informed adversary evidence lacks its final root snapshot")
	}
	return nil
}
