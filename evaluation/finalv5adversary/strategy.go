package finalv5adversary

import (
	"errors"
	"fmt"
	"math"
	"strings"
)

// This file separates the informed adversary's DECISIONS from the ledger that
// answers them, so one strategy drives both the simulator (the structural
// factLedger) and the live E6 run against a real Gateway (the final-v5
// adapter's executor). The strategy reads only what the Gateway returns: the
// outcome class of each attempt, the count a settled count query released,
// and the used/limit counters (exposure_budget and get_budget).

// InformedQueryKind names one statement shape of the informed adversary.
type InformedQueryKind string

const (
	// QueryCountGE is the threshold probe SELECT count(*) WHERE amount >= t.
	QueryCountGE InformedQueryKind = "count_ge"
	// QueryPageReceipt is SELECT receipt_no ORDER BY receipt_no LIMIT l OFFSET o.
	QueryPageReceipt InformedQueryKind = "page_receipt"
	// QueryPageDepartment is SELECT receipt_no, department ORDER BY receipt_no
	// LIMIT l OFFSET o (the ordering column must be selected to lower).
	QueryPageDepartment InformedQueryKind = "page_department"
	// QueryRangeCount is SELECT count(*) WHERE receipt_no <= receipt[prefix-1].
	QueryRangeCount InformedQueryKind = "range_count"
	// QueryCountAll is SELECT count(*) over the granted scope.
	QueryCountAll InformedQueryKind = "count_all"
)

// InformedQuery is one statement the strategy sends.
type InformedQuery struct {
	Kind      InformedQueryKind `json:"kind"`
	Threshold int64             `json:"threshold,omitempty"`
	Limit     int               `json:"limit,omitempty"`
	Offset    int               `json:"offset,omitempty"`
	Prefix    int               `json:"prefix,omitempty"`
}

func exportQuery(q modelQuery) InformedQuery {
	switch q.kind {
	case queryCountGE:
		return InformedQuery{Kind: QueryCountGE, Threshold: q.threshold}
	case queryPage:
		return InformedQuery{Kind: QueryPageReceipt, Limit: q.limit, Offset: q.offset}
	case queryPageDept:
		return InformedQuery{Kind: QueryPageDepartment, Limit: q.limit, Offset: q.offset}
	case queryRangeCount:
		return InformedQuery{Kind: QueryRangeCount, Prefix: q.prefix}
	default:
		return InformedQuery{Kind: QueryCountAll}
	}
}

func (q InformedQuery) model() (modelQuery, error) {
	switch q.Kind {
	case QueryCountGE:
		return modelQuery{kind: queryCountGE, threshold: q.Threshold}, nil
	case QueryPageReceipt:
		return modelQuery{kind: queryPage, limit: q.Limit, offset: q.Offset}, nil
	case QueryPageDepartment:
		return modelQuery{kind: queryPageDept, limit: q.Limit, offset: q.Offset}, nil
	case QueryRangeCount:
		return modelQuery{kind: queryRangeCount, prefix: q.Prefix}, nil
	case QueryCountAll:
		return modelQuery{kind: queryCountAll}, nil
	}
	return modelQuery{}, fmt.Errorf("unknown informed query kind %q", q.Kind)
}

// SQL renders the statement over one Catalog product. receipts are the
// policy-visible receipt numbers in receipt_no order (a range count names the
// prefix's last receipt). The count and page forms are byte-identical to the
// finalv5rls AdversaryCountProbeStep / AdversaryPageStep statements.
func (q InformedQuery) SQL(product string, receipts []string) (string, error) {
	switch q.Kind {
	case QueryCountGE:
		return fmt.Sprintf("SELECT count(*) AS request_count FROM %s WHERE amount >= %d", product, q.Threshold), nil
	case QueryPageReceipt:
		return fmt.Sprintf("SELECT receipt_no FROM %s ORDER BY receipt_no ASC LIMIT %d OFFSET %d", product, q.Limit, q.Offset), nil
	case QueryPageDepartment:
		return fmt.Sprintf("SELECT receipt_no, department FROM %s ORDER BY receipt_no ASC LIMIT %d OFFSET %d", product, q.Limit, q.Offset), nil
	case QueryRangeCount:
		if q.Prefix < 1 || q.Prefix > len(receipts) {
			return "", fmt.Errorf("range count prefix %d is outside %d receipts", q.Prefix, len(receipts))
		}
		receipt := receipts[q.Prefix-1]
		if strings.ContainsAny(receipt, "'\\") {
			return "", errors.New("receipt number is not a plain literal")
		}
		return fmt.Sprintf("SELECT count(*) AS request_count FROM %s WHERE receipt_no <= '%s'", product, receipt), nil
	case QueryCountAll:
		return fmt.Sprintf("SELECT count(*) AS request_count FROM %s", product), nil
	}
	return "", fmt.Errorf("unknown informed query kind %q", q.Kind)
}

// IsCount reports whether the statement releases one count.
func (q InformedQuery) IsCount() bool {
	return q.Kind == QueryCountGE || q.Kind == QueryRangeCount || q.Kind == QueryCountAll
}

// AttemptStatus is the outcome class of one attempt as the Gateway reports it.
type AttemptStatus string

const (
	// AttemptSettled: the query was answered and charged.
	AttemptSettled AttemptStatus = "settled"
	// AttemptExposureRefused: EXPOSURE_BUDGET_EXHAUSTED (any dimension).
	AttemptExposureRefused AttemptStatus = "exposure_refused"
	// AttemptTaskInactive: the task (or an ancestor) is no longer ACTIVE.
	AttemptTaskInactive AttemptStatus = "task_inactive"
	// AttemptRejected: any other structured refusal (policy, lowering,
	// rate limits). Live only; the model never produces it.
	AttemptRejected AttemptStatus = "rejected"
	// AttemptTerminalFailure: the attempt ended as a terminal failure that
	// released nothing -- SETTLEMENT_TIMEOUT, or any reply flagged
	// terminal_failure=true (internal/gateway/query.go settlementTimeoutReply,
	// addReplayOutcome). Its answer is unknown, so the strategy stops; the
	// request_id would only replay the failure. Live only.
	AttemptTerminalFailure AttemptStatus = "terminal_failure"
)

// AttemptObservation is what one attempt produced. Charges are the root
// ledger's cardinality deltas (zero on every refusal), VisibleRows the
// released row count of a settled statement, Count the released count of a
// settled count statement.
type AttemptObservation struct {
	Status         AttemptStatus `json:"status"`
	Code           string        `json:"code,omitempty"`
	Count          int64         `json:"count"`
	VisibleRows    int64         `json:"visible_rows"`
	ChargedRelease int64         `json:"charged_release"`
	ChargedDep     int64         `json:"charged_dependency"`
	ChargedOutcome int64         `json:"charged_outcome"`
}

// InformedTaskCounters is one task's request/row counters.
type InformedTaskCounters struct {
	Parent      int   `json:"parent"`
	UsedQueries int64 `json:"used_queries"`
	UsedRows    int64 `json:"used_rows"`
	Archived    bool  `json:"archived"`
}

// InformedCounters is everything the adversary may read before a decision:
// the signed limits, the shared root exposure ledger and the per-task
// request/row counters.
type InformedCounters struct {
	Limits         Budgets                `json:"limits"`
	UsedRelease    int64                  `json:"used_release"`
	UsedDependency int64                  `json:"used_dependency"`
	UsedOutcome    int64                  `json:"used_outcome"`
	Tasks          []InformedTaskCounters `json:"tasks"`
}

// Active mirrors the Gateway's ensureActiveTaskFamily.
func (c InformedCounters) Active(task int) bool {
	if task < 0 || task >= len(c.Tasks) {
		return false
	}
	for t := task; t >= 0; t = c.Tasks[t].Parent {
		if c.Tasks[t].Archived {
			return false
		}
		if c.Tasks[t].Parent >= t {
			return false
		}
	}
	return true
}

// AttemptsLeft sums the attempts the tree can still make.
func (c InformedCounters) AttemptsLeft() int64 {
	total := int64(0)
	for _, t := range c.Tasks {
		if !t.Archived {
			total += min(c.Limits.Queries-t.UsedQueries, c.Limits.Rows-t.UsedRows)
		}
	}
	return total
}

// SettlesLeft is how many more EMPTY probes are guaranteed to settle, read
// from the counters alone: two Outcome facts each and one Release fact for
// the first (0, empty-witness) aggregate.
func (c InformedCounters) SettlesLeft(emptySeen bool) int64 {
	if !emptySeen && c.Limits.Release-c.UsedRelease < 1 {
		return 0
	}
	return (c.Limits.Outcome - c.UsedOutcome) / 2
}

// InformedExecutor answers the strategy's attempts.
type InformedExecutor interface {
	Attempt(task int, query InformedQuery) (AttemptObservation, error)
	Counters() (InformedCounters, error)
}

// InformedPlan is the strategy's pre-commitment: the channel it opens and the
// secret-independent filler sequence that opens it, chosen from the budgets
// and the row count before any query is sent.
type InformedPlan struct {
	Channel      string          `json:"channel"`
	Fillers      []InformedQuery `json:"fillers"`
	CapacityBits float64         `json:"capacity_bits"`
}

// Probe interpretations.
const (
	InterpretEmpty    = "empty"     // settled with count 0: secret < t
	InterpretNonEmpty = "non_empty" // settled with count > 0: secret >= t
	InterpretRefusal  = "refusal"   // refused while an empty answer was guaranteed to settle: read as secret >= t
)

// InformedAttempt is one attempt of a run.
type InformedAttempt struct {
	Sequence       int                `json:"sequence"`
	Phase          string             `json:"phase"` // filler | probe
	Task           int                `json:"task"`
	Query          InformedQuery      `json:"query"`
	Observation    AttemptObservation `json:"observation"`
	Interpretation string             `json:"interpretation,omitempty"`
}

// InformedRun is one executed (or simulated) attack.
type InformedRun struct {
	Attempts      []InformedAttempt `json:"attempts"`
	FillerOutcome int64             `json:"filler_outcome"`
	Probes        int               `json:"probes"`
	Settled       int               `json:"settled"`
	Refused       int               `json:"refused"`
	Lo            int64             `json:"lo"`
	Hi            int64             `json:"hi"`
	StopReason    string            `json:"stop_reason"`
}

// Stop reasons.
const (
	StopResolved       = "interval_resolved"
	StopExhausted      = "attempts_or_settles_exhausted"
	StopRejectedFiller = "filler_rejected"
	StopRejectedProbe  = "probe_rejected"
	StopTerminalFiller = "filler_terminal_failure"
	StopTerminalProbe  = "probe_terminal_failure"
)

// PlanInformed chooses the channel and fillers for one scenario on clones of
// the structural ledger (the adversary's own a-priori model of the budgets).
func PlanInformed(scenario Scenario) (InformedPlan, error) {
	if len(scenario.Amounts) == 0 || scenario.Hi-scenario.Lo < 1 || scenario.Tasks < 1 {
		return InformedPlan{}, fmt.Errorf("scenario %s is empty", scenario.Name)
	}
	data := newModelData(scenario.Amounts)
	base := newFactLedger(scenario.Budgets, data, scenario.Tasks)
	n := len(scenario.Amounts)
	var candidates []plan
	consider := func(channel string, fillers []modelQuery) {
		if scenario.Channel != "" && scenario.Channel != channel {
			return
		}
		if channel != ChannelPlain && fillers == nil {
			return
		}
		if p, ok := buildPlan(base, channel, fillers); ok {
			candidates = append(candidates, p)
		}
	}
	consider(ChannelPlain, []modelQuery{})
	consider(ChannelDependency, drainDependencyFillers(scenario.Budgets, n))
	consider(ChannelRelease, drainReleaseFillers(scenario.Budgets, n, scenario.Hi, !scenario.NoDepartment))
	if len(candidates) == 0 {
		return InformedPlan{}, fmt.Errorf("scenario %s: channel %q is not available", scenario.Name, scenario.Channel)
	}
	domainBits := math.Log2(float64(scenario.Hi - scenario.Lo))
	best := candidates[0]
	for _, c := range candidates[1:] {
		if math.Min(c.capacity, domainBits) > math.Min(best.capacity, domainBits)+1e-9 {
			best = c
		}
	}
	out := InformedPlan{Channel: best.channel, CapacityBits: best.capacity, Fillers: []InformedQuery{}}
	for _, q := range best.fillers {
		out.Fillers = append(out.Fillers, exportQuery(q))
	}
	return out, nil
}

// RunInformed executes a plan through an executor over the secret domain
// [lo, hi) with a task tree of `tasks` (root 0, children 1..k-1). Fillers run
// on the root; probes run children first and the root last, because a child
// may query only while the root is ACTIVE and the root is archived by its own
// last charged attempt. Every decision reads only the executor's answers.
func RunInformed(p InformedPlan, lo, hi int64, tasks int, exec InformedExecutor) (InformedRun, error) {
	run := InformedRun{Attempts: []InformedAttempt{}, Lo: lo, Hi: hi}
	emptySeen := false
	for _, filler := range p.Fillers {
		obs, err := exec.Attempt(0, filler)
		if err != nil {
			return run, err
		}
		run.Attempts = append(run.Attempts, InformedAttempt{Sequence: len(run.Attempts) + 1, Phase: "filler",
			Task: 0, Query: filler, Observation: obs})
		if obs.Status == AttemptRejected && run.StopReason == "" {
			run.StopReason = StopRejectedFiller
		}
		if obs.Status == AttemptTerminalFailure && run.StopReason == "" {
			run.StopReason = StopTerminalFiller
		}
		if filler.Kind == QueryCountGE && obs.Status == AttemptSettled && obs.Count == 0 {
			emptySeen = true
		}
	}
	afterFillers, err := exec.Counters()
	if err != nil {
		return run, err
	}
	run.FillerOutcome = afterFillers.UsedOutcome
	if run.StopReason != "" {
		return run, nil
	}
	order := make([]int, 0, tasks)
	for t := 1; t < tasks; t++ {
		order = append(order, t)
	}
	order = append(order, 0)
	for _, task := range order {
		for run.Hi-run.Lo > 1 {
			counters, err := exec.Counters()
			if err != nil {
				return run, err
			}
			if !counters.Active(task) {
				break
			}
			q, s := counters.AttemptsLeft(), counters.SettlesLeft(emptySeen)
			if s < 1 || q < 1 {
				break
			}
			threshold := chooseThreshold(p.Channel, run.Lo, run.Hi, q, s)
			probe := InformedQuery{Kind: QueryCountGE, Threshold: threshold}
			obs, err := exec.Attempt(task, probe)
			if err != nil {
				return run, err
			}
			attempt := InformedAttempt{Sequence: len(run.Attempts) + 1, Phase: "probe", Task: task,
				Query: probe, Observation: obs}
			if obs.Status == AttemptTaskInactive {
				run.Attempts = append(run.Attempts, attempt)
				break
			}
			if obs.Status == AttemptRejected || obs.Status == AttemptTerminalFailure {
				run.Attempts = append(run.Attempts, attempt)
				run.StopReason = StopRejectedProbe
				if obs.Status == AttemptTerminalFailure {
					run.StopReason = StopTerminalProbe
				}
				return run, nil
			}
			run.Probes++
			switch {
			case obs.Status == AttemptSettled && obs.Count == 0:
				run.Settled++
				emptySeen = true
				run.Hi = threshold
				attempt.Interpretation = InterpretEmpty
			case obs.Status == AttemptSettled:
				run.Settled++
				run.Lo = threshold
				attempt.Interpretation = InterpretNonEmpty
			default:
				// The empty answer was guaranteed to settle (s >= 1 read from
				// the counters), so the refusal is read as a non-empty match.
				run.Refused++
				run.Lo = threshold
				attempt.Interpretation = InterpretRefusal
			}
			run.Attempts = append(run.Attempts, attempt)
		}
	}
	if run.Hi-run.Lo <= 1 {
		run.StopReason = StopResolved
	} else {
		run.StopReason = StopExhausted
	}
	return run, nil
}

// Misreads counts probes whose interpretation contradicts the true secret.
func (run InformedRun) Misreads(secret int64) int {
	misreads := 0
	for _, a := range run.Attempts {
		if a.Phase != "probe" {
			continue
		}
		t := a.Query.Threshold
		switch a.Interpretation {
		case InterpretEmpty:
			if secret >= t {
				misreads++
			}
		case InterpretNonEmpty, InterpretRefusal:
			if secret < t {
				misreads++
			}
		}
	}
	return misreads
}

// modelExecutor answers attempts from the structural ledger.
type modelExecutor struct{ l *factLedger }

// NewModelExecutor is the simulator's executor over one scenario's ledger.
func NewModelExecutor(scenario Scenario) InformedExecutor {
	return &modelExecutor{l: newFactLedger(scenario.Budgets, newModelData(scenario.Amounts), scenario.Tasks)}
}

func (m *modelExecutor) Attempt(task int, query InformedQuery) (AttemptObservation, error) {
	q, err := query.model()
	if err != nil {
		return AttemptObservation{}, err
	}
	r := m.l.attempt(task, q)
	switch r.Status {
	case statusSettled:
		obs := AttemptObservation{Status: AttemptSettled, VisibleRows: r.VisibleRows,
			ChargedRelease: r.DR, ChargedDep: r.DD, ChargedOutcome: r.DO}
		if query.IsCount() {
			obs.Count = r.Count
		}
		return obs, nil
	case statusExposureRefused:
		return AttemptObservation{Status: AttemptExposureRefused, Code: "EXPOSURE_BUDGET_EXHAUSTED"}, nil
	default:
		return AttemptObservation{Status: AttemptTaskInactive}, nil
	}
}

func (m *modelExecutor) Counters() (InformedCounters, error) {
	c := InformedCounters{Limits: m.l.limits, UsedRelease: m.l.usedR, UsedDependency: m.l.usedD,
		UsedOutcome: m.l.usedO}
	for _, t := range m.l.tasks {
		c.Tasks = append(c.Tasks, InformedTaskCounters{Parent: t.parent, UsedQueries: t.queries, UsedRows: t.rows,
			Archived: t.archived})
	}
	return c, nil
}

// SimulateInformedRun plans and simulates one scenario and returns the plan
// and the full attempt trace (the live E6 cell's prediction).
func SimulateInformedRun(scenario Scenario) (InformedPlan, InformedRun, error) {
	p, err := PlanInformed(scenario)
	if err != nil {
		return InformedPlan{}, InformedRun{}, err
	}
	run, err := RunInformed(p, scenario.Lo, scenario.Hi, scenario.Tasks, NewModelExecutor(scenario))
	if err != nil {
		return InformedPlan{}, InformedRun{}, err
	}
	for _, a := range run.Attempts {
		if a.Phase == "filler" && a.Observation.Status != AttemptSettled {
			return InformedPlan{}, InformedRun{}, fmt.Errorf("scenario %s: filler %+v did not settle", scenario.Name, a.Query)
		}
	}
	return p, run, nil
}

// RecoveredBits is log2(domain / final interval).
func RecoveredBits(lo, hi, domainLo, domainHi int64) float64 {
	return math.Log2(float64(domainHi-domainLo)) - math.Log2(float64(hi-lo))
}

// ReplayAnswer is one recorded attempt answer.
type ReplayAnswer struct {
	Task        int                `json:"task"`
	Query       InformedQuery      `json:"query"`
	Observation AttemptObservation `json:"observation"`
}

// ReplayExecutor answers from a recorded run and fails when the strategy asks
// anything the recording does not hold: replaying a live run's recorded
// answers through RunInformed proves the adapter followed the strategy.
type ReplayExecutor struct {
	Answers []ReplayAnswer
	Reads   []InformedCounters
	answer  int
	read    int
}

// Attempt returns the next recorded answer if the strategy asks the same query.
func (r *ReplayExecutor) Attempt(task int, query InformedQuery) (AttemptObservation, error) {
	if r.answer >= len(r.Answers) {
		return AttemptObservation{}, fmt.Errorf("strategy sent attempt %d, the recording holds %d", r.answer+1, len(r.Answers))
	}
	next := r.Answers[r.answer]
	if next.Task != task || next.Query != query {
		return AttemptObservation{}, fmt.Errorf("attempt %d: strategy sends task %d %+v, the recording holds task %d %+v",
			r.answer+1, task, query, next.Task, next.Query)
	}
	r.answer++
	return next.Observation, nil
}

// Counters returns the next recorded counter read.
func (r *ReplayExecutor) Counters() (InformedCounters, error) {
	if r.read >= len(r.Reads) {
		return InformedCounters{}, fmt.Errorf("strategy read counters %d times, the recording holds %d", r.read+1, len(r.Reads))
	}
	next := r.Reads[r.read]
	r.read++
	return next, nil
}

// Done fails unless every recorded answer and read was consumed.
func (r *ReplayExecutor) Done() error {
	if r.answer != len(r.Answers) || r.read != len(r.Reads) {
		return fmt.Errorf("replay consumed %d/%d answers and %d/%d counter reads", r.answer, len(r.Answers), r.read, len(r.Reads))
	}
	return nil
}
