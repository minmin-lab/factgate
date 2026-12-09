package finalv5adversary

import (
	"fmt"
	"reflect"
)

// The E6 simulator rests on eight assumptions that reading the code could not
// settle (review-2026-12/e6-informed-adversary.md section 8). A live run
// judges each one from what the Gateway actually did. A refuted assumption is
// a result, never a reason to fail the sample; an assumption the run's
// statements never touch is reported as not exercised.

// Assumption verdicts.
const (
	AssumptionConfirmed    = "confirmed"
	AssumptionRefuted      = "refuted"
	AssumptionNotExercised = "not_exercised"
)

// AssumptionIDs in report order.
var AssumptionIDs = []string{"A1", "A2", "A3", "A4", "A5", "A6", "A7", "A8"}

// AssumptionVerdict is one assumption's judgement and the observation it
// rests on.
type AssumptionVerdict struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Basis  string `json:"basis"`
}

// AssumptionInputs is what the judgement reads. Observed and Predicted are
// the live run and the simulator's run of the same cell; Check and
// CheckPredicted are the separate assumption-check root (count_all, then a
// range count) live and simulated; ChildBudgetsEqual is nil for k = 1.
type AssumptionInputs struct {
	Rows              int
	Observed          InformedRun
	Predicted         InformedRun
	Check             []InformedAttempt
	CheckPredicted    []InformedAttempt
	ChildBudgetsEqual *bool
}

func verdict(id, status, format string, args ...any) AssumptionVerdict {
	return AssumptionVerdict{ID: id, Status: status, Basis: fmt.Sprintf(format, args...)}
}

func sameCharges(left, right AttemptObservation) bool {
	return left.ChargedRelease == right.ChargedRelease && left.ChargedDep == right.ChargedDep &&
		left.ChargedOutcome == right.ChargedOutcome
}

func chargeText(o AttemptObservation) string {
	return fmt.Sprintf("%s R%d/D%d/O%d rows %d", o.Status, o.ChargedRelease, o.ChargedDep, o.ChargedOutcome, o.VisibleRows)
}

// JudgeAssumptions derives A1-A8 from the observed attempts. It is a pure
// function of its inputs so the sealed-evidence validator recomputes it.
func JudgeAssumptions(in AssumptionInputs) []AssumptionVerdict {
	all := append(append([]InformedAttempt(nil), in.Observed.Attempts...), in.Check...)
	out := make([]AssumptionVerdict, 0, len(AssumptionIDs))

	// A1: the empty aggregate (0, empty witness) is one Release fact reused
	// across thresholds: only the first settled empty count charges R.
	var empties []InformedAttempt
	for _, a := range in.Observed.Attempts {
		if a.Query.Kind == QueryCountGE && a.Observation.Status == AttemptSettled && a.Observation.Count == 0 {
			empties = append(empties, a)
		}
	}
	switch {
	case len(empties) < 2:
		out = append(out, verdict("A1", AssumptionNotExercised, "%d settled empty threshold count(s); reuse needs two", len(empties)))
	default:
		status := AssumptionConfirmed
		if empties[0].Observation.ChargedRelease != 1 {
			status = AssumptionRefuted
		}
		for _, a := range empties[1:] {
			if a.Observation.ChargedRelease != 0 {
				status = AssumptionRefuted
			}
		}
		out = append(out, verdict("A1", status, "%d settled empty counts; first charged R=%d, later R=%v",
			len(empties), empties[0].Observation.ChargedRelease, releaseCharges(empties[1:])))
	}

	// A2 (as corrected by the live pilot, pilot-e6-informed-03/-04): the
	// department page SELECTs its ordering column receipt_no (the lowering
	// refuses ORDER BY an unselected column), is admitted, and charges exactly
	// what the model charges: Release = its rows' receipt and department cells
	// not yet released, Dependency = its rows' row, receipt and department
	// facts not yet charged (every visible cell's witness enters Dependency),
	// Outcome = one composite. Status, visible rows and all three charges
	// must equal the prediction.
	a2 := verdict("A2", AssumptionNotExercised, "the plan sends no department page")
	for _, a := range in.Observed.Attempts {
		if a.Query.Kind != QueryPageDepartment {
			continue
		}
		predicted, found := attemptAt(in.Predicted.Attempts, a.Sequence, a.Query)
		switch {
		case a.Observation.Status != AttemptSettled:
			a2 = verdict("A2", AssumptionRefuted, "department page LIMIT %d was %s (%s)", a.Query.Limit,
				a.Observation.Status, a.Observation.Code)
		case !found || !sameCharges(a.Observation, predicted.Observation) || a.Observation.VisibleRows != predicted.Observation.VisibleRows:
			a2 = verdict("A2", AssumptionRefuted, "department page observed %s, model %s",
				chargeText(a.Observation), chargeText(predicted.Observation))
		default:
			a2 = verdict("A2", AssumptionConfirmed, "department page LIMIT %d settled with %s as modelled",
				a.Query.Limit, chargeText(a.Observation))
		}
		break
	}
	out = append(out, a2)

	// A3: receipt-prefix and whole-scope counts charge as modelled (checked
	// on the separate assumption-check root, and on any filler that uses them).
	a3checked, a3refuted, a3basis := 0, false, ""
	compare := func(observed, predicted []InformedAttempt) {
		for _, a := range observed {
			if a.Query.Kind != QueryRangeCount && a.Query.Kind != QueryCountAll {
				continue
			}
			p, found := attemptAt(predicted, a.Sequence, a.Query)
			a3checked++
			if !found || a.Observation.Status != AttemptSettled || !sameCharges(a.Observation, p.Observation) ||
				a.Observation.Count != p.Observation.Count {
				a3refuted = true
				a3basis += fmt.Sprintf("%s: observed %s count %d, model %s count %d; ", a.Query.Kind,
					chargeText(a.Observation), a.Observation.Count, chargeText(p.Observation), p.Observation.Count)
			}
		}
	}
	compare(in.Observed.Attempts, in.Predicted.Attempts)
	compare(in.Check, in.CheckPredicted)
	switch {
	case a3checked == 0:
		out = append(out, verdict("A3", AssumptionNotExercised, "no receipt-prefix or whole-scope count was sent"))
	case a3refuted:
		out = append(out, verdict("A3", AssumptionRefuted, "%s", a3basis))
	default:
		out = append(out, verdict("A3", AssumptionConfirmed, "%d count(s) charged exactly as modelled", a3checked))
	}

	// A4: a page's visible rows equal its LIMIT within the granted rows.
	pages, truncated := 0, 0
	for _, a := range in.Observed.Attempts {
		if a.Query.Kind != QueryPageReceipt && a.Query.Kind != QueryPageDepartment || a.Observation.Status != AttemptSettled {
			continue
		}
		pages++
		want := int64(min(a.Query.Limit, max(0, in.Rows-a.Query.Offset)))
		if a.Observation.VisibleRows != want {
			truncated++
		}
	}
	switch {
	case pages == 0:
		out = append(out, verdict("A4", AssumptionNotExercised, "no page settled"))
	case truncated > 0:
		out = append(out, verdict("A4", AssumptionRefuted, "%d of %d settled pages released fewer rows than LIMIT", truncated, pages))
	default:
		out = append(out, verdict("A4", AssumptionConfirmed, "%d settled page(s) released exactly LIMIT rows", pages))
	}

	// A5: no time, rate or concurrency limit intervened: every attempt
	// ended settled, exposure-refused or turned away by an archived task. A
	// terminal failure (SETTLEMENT_TIMEOUT: the settlement deadline expired)
	// is such a limit.
	var others []string
	for _, a := range all {
		if a.Observation.Status == AttemptRejected || a.Observation.Status == AttemptTerminalFailure {
			others = append(others, a.Observation.Code)
		}
	}
	if len(others) == 0 {
		out = append(out, verdict("A5", AssumptionConfirmed, "%d attempts, none refused for a reason other than exposure or task state", len(all)))
	} else {
		out = append(out, verdict("A5", AssumptionRefuted, "attempts refused with %v", others))
	}

	// A6: the row count is learnable with one count costing R1 and O1.
	a6 := verdict("A6", AssumptionNotExercised, "no whole-scope count on the check root")
	for _, a := range in.Check {
		if a.Query.Kind != QueryCountAll {
			continue
		}
		if a.Observation.Status == AttemptSettled && a.Observation.Count == int64(in.Rows) &&
			a.Observation.ChargedRelease == 1 && a.Observation.ChargedOutcome == 1 {
			a6 = verdict("A6", AssumptionConfirmed, "count(*) released n=%d for %s", in.Rows, chargeText(a.Observation))
		} else {
			a6 = verdict("A6", AssumptionRefuted, "count(*) observed %s count %d, n=%d", chargeText(a.Observation),
				a.Observation.Count, in.Rows)
		}
		break
	}
	out = append(out, a6)

	// A7: a delegated child signs the parent's full budget vector.
	switch {
	case in.ChildBudgetsEqual == nil:
		out = append(out, verdict("A7", AssumptionNotExercised, "k = 1: no delegated child"))
	case *in.ChildBudgetsEqual:
		out = append(out, verdict("A7", AssumptionConfirmed, "every child signed the root's budget vector"))
	default:
		out = append(out, verdict("A7", AssumptionRefuted, "a child signed a narrower budget than the root"))
	}

	// A8: a settled single-atom threshold probe costs exactly two Outcome
	// facts (the cheaper combined-predicate probe is not exercised).
	settled, off := 0, 0
	for _, a := range in.Observed.Attempts {
		if a.Phase != "probe" || a.Observation.Status != AttemptSettled {
			continue
		}
		settled++
		if a.Observation.ChargedOutcome != 2 {
			off++
		}
	}
	switch {
	case settled == 0:
		out = append(out, verdict("A8", AssumptionNotExercised, "no probe settled"))
	case off > 0:
		out = append(out, verdict("A8", AssumptionRefuted, "%d of %d settled probes did not charge exactly two Outcome facts", off, settled))
	default:
		out = append(out, verdict("A8", AssumptionConfirmed,
			"%d settled probe(s), each charged two Outcome facts; combined-predicate probes (Delta O = 1) not exercised", settled))
	}
	return out
}

func releaseCharges(attempts []InformedAttempt) []int64 {
	out := make([]int64, len(attempts))
	for i, a := range attempts {
		out[i] = a.Observation.ChargedRelease
	}
	return out
}

func attemptAt(attempts []InformedAttempt, sequence int, query InformedQuery) (InformedAttempt, bool) {
	for _, a := range attempts {
		if a.Sequence == sequence && reflect.DeepEqual(a.Query, query) {
			return a, true
		}
	}
	return InformedAttempt{}, false
}

// FirstDivergence is the 1-based sequence of the first attempt where the
// observed run differs from the prediction (query, task, outcome class,
// count or charges), or 0 when the runs agree.
func FirstDivergence(observed, predicted InformedRun) int {
	for i := 0; i < max(len(observed.Attempts), len(predicted.Attempts)); i++ {
		if i >= len(observed.Attempts) || i >= len(predicted.Attempts) {
			return i + 1
		}
		o, p := observed.Attempts[i], predicted.Attempts[i]
		if o.Task != p.Task || !reflect.DeepEqual(o.Query, p.Query) || o.Observation.Status != p.Observation.Status ||
			o.Observation.Count != p.Observation.Count || !sameCharges(o.Observation, p.Observation) ||
			o.Interpretation != p.Interpretation {
			return i + 1
		}
	}
	if observed.Lo != predicted.Lo || observed.Hi != predicted.Hi {
		return len(observed.Attempts) + 1
	}
	return 0
}

// CheckSequence is the assumption-check root's fixed statements: the row
// count (A6, A3 whole-scope) and a two-row receipt prefix count (A3).
var CheckSequence = []InformedQuery{{Kind: QueryCountAll}, {Kind: QueryRangeCount, Prefix: 2}}

// SimulateCheck runs CheckSequence on a fresh single-task root of the tier.
func SimulateCheck(amounts []int64, budgets Budgets) ([]InformedAttempt, error) {
	exec := NewModelExecutor(Scenario{Amounts: amounts, Budgets: budgets, Tasks: 1})
	var out []InformedAttempt
	for i, q := range CheckSequence {
		obs, err := exec.Attempt(0, q)
		if err != nil {
			return nil, err
		}
		out = append(out, InformedAttempt{Sequence: i + 1, Phase: "check", Task: 0, Query: q, Observation: obs})
	}
	return out, nil
}
