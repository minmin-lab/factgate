package finalv5adversary

import (
	"fmt"
	"math"
	"math/big"
	"sort"
	"strconv"
)

// This file is the E6 informed adversary (review 2026-12): an adaptive
// threshold search that reads the ledger's used/limit counters, spends
// secret-independent filler queries to drain one exposure dimension, and
// then asks threshold probes whose informative answer is the REFUSAL.
//
// The ledger model is a structural transcription of the gateway's accounting
// (file:symbol citations are in factLedger.attempt); its per-step novelty is
// cross-checked against the RLS oracle's string fact sets on the frozen
// fixture by TestFactLedgerMatchesOracleLedger.

// Budgets is one task's signed budget vector. A delegated child signs
// min(child, parent) of every limit (internal/gateway/tasks.go
// constrainDelegatedBudget), so a maximal k-task tree repeats one vector:
// B_Q and B_rows are per task (control budget_ledger is keyed by task_id),
// B_R/B_D/B_O are one shared root ledger (v5_exposure_root_heads is keyed
// by root_task_id) checked against both the root and the task limits
// (internal/control/ordinal_exposure.go exceedsOrdinalLimit).
type Budgets struct {
	Name       string `json:"name"`
	Release    int64  `json:"max_release_facts"`
	Dependency int64  `json:"max_influence_facts"`
	Outcome    int64  `json:"max_outcome_facts"`
	Queries    int64  `json:"max_queries"`
	Rows       int64  `json:"max_rows"`
}

// TierBudgets lifts a frozen tier into the informed model.
func TierBudgets(tier Tier) Budgets {
	return Budgets{Name: tier.Name, Release: tier.MaxRelease, Dependency: tier.MaxDependency,
		Outcome: tier.MaxOutcome, Queries: tier.MaxQueries, Rows: ResourceRows}
}

// DrainTier is the E6 "adversary-drain" budget profile: the owner tier with
// B_D cut from the whole evidence universe (6 rows x dept/receipt_no/amount =
// 18) to the secret-independent part of it (6 rows x dept/receipt_no = 12),
// so a filler page can drain Dependency to zero remaining. It is the
// registered profile adversary-drain (config/profiles/adversary-drain.catalog.yaml,
// contract release v1.14) and carries only the live informed cells, so it is
// not one of the frozen bisection/greedy Tiers.
var DrainTier = Tier{Name: "drain", BudgetProfile: "final-v5-adversary-drain-v1",
	MaxRelease: 10, MaxDependency: 12, MaxOutcome: 12, MaxQueries: 24}

// DefaultRoute is the default low-sensitivity route
// (final-v5-baseline-low-v1 in config/profiles/*.catalog.yaml).
var DefaultRoute = Budgets{Name: "default-route", Release: 2000000, Dependency: 8000000,
	Outcome: 128, Queries: 128, Rows: 400000}

// Dependency facts of one policy-visible row, as the single-product V5
// ordinal path derives them (internal/gateway/ordinal_derivation.go):
//   - buildMember/buildSourceMember start every provenance member's witness
//     with the row's own fact (directOrdinalWitness(row.Row), a row ordinal
//     of the snapshot dictionary, ordinal.RowRefs.Row);
//   - mergeOuterFields folds in the cell of every caller predicate field
//     (OuterPredicates; buildSingleOrdinalProgram has no leaf predicates, and
//     the task's department scope is not a caller predicate);
//   - commitUngrouped adds that row witness AND the witness of every visible
//     cell (the cell's own fact) to Influence; acceptGrouped adds the row
//     witness and the aggregate input (count(*): the row witness).
//
// So a count depends on the matching rows' row facts plus their predicate
// cells, and a page on its rows' row facts plus every selected cell.
// cellRow was called cellDept before the live run (pilot-e6-informed-03/-04):
// the per-row fact the model charged for every statement is the row fact, and
// the department cell is a separate fact that only a page SELECTing department
// charges (3 on the owner-wide department page, which the old model missed).
const (
	cellRow uint8 = 1 << iota
	cellReceipt
	cellAmount
	cellDepartment
)

type queryKind int

const (
	// SELECT count(*) WHERE amount >= t: depends on row+amount of the
	// matching rows only (positive provenance; an empty match has an empty
	// witness, ordinal_derivation.go Finish "Empty global aggregates have a
	// valid empty witness"); releases one aggregate fact keyed by (value,
	// witness) without the literal (finalv5rls AdversaryCountProbeStep);
	// Outcome = one predicate atom + one composite.
	queryCountGE queryKind = iota
	// SELECT receipt_no ORDER BY receipt_no LIMIT l OFFSET o: releases the
	// page's receipt_no cells, depends on row+receipt_no, one composite.
	queryPage
	// SELECT count(*) WHERE receipt_no <= receipt[m-1]: row+receipt_no of
	// the first m rows, one aggregate Release fact, atom + composite
	// (confirmed live, A3).
	queryRangeCount
	// SELECT count(*) over the whole scope: the row fact of every row, one
	// aggregate Release fact, one composite and no caller atom (confirmed
	// live, A3/A6).
	queryCountAll
	// SELECT receipt_no, department ORDER BY receipt_no LIMIT l OFFSET o:
	// the lowering refuses ORDER BY a column that is not selected
	// (internal/sqllowering ORDER_FIELD_NOT_SELECTED), so the page selects its
	// ordering column. It releases the page's receipt_no and department cells
	// (the receipt cells are already released when a receipt page over the
	// same rows came first) and depends on row+receipt_no+department: the
	// department cell is a visible cell's witness (confirmed live, A2).
	queryPageDept
)

type modelQuery struct {
	kind      queryKind
	threshold int64
	limit     int
	offset    int
	prefix    int
}

func (q modelQuery) text() string {
	switch q.kind {
	case queryCountGE:
		return "count|amount>=" + strconv.FormatInt(q.threshold, 10)
	case queryPage:
		return fmt.Sprintf("page|%d|%d", q.limit, q.offset)
	case queryRangeCount:
		return fmt.Sprintf("count|receipt<=#%d", q.prefix)
	case queryPageDept:
		return fmt.Sprintf("page-dept|%d|%d", q.limit, q.offset)
	default:
		return "count|all"
	}
}

// modelData is the policy-visible relation: amounts in receipt_no order.
type modelData struct {
	amounts       []int64
	byAmount      []int32 // row indices by amount descending (stable)
	sortedDesc    []int64
	prefixReceipt []uint64 // additive set hash of rows[0:m]
	prefixAmount  []uint64 // additive set hash of byAmount[0:k]
}

func splitmix64(x uint64) uint64 {
	x += 0x9e3779b97f4a7c15
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return x ^ (x >> 31)
}

func newModelData(amounts []int64) *modelData {
	n := len(amounts)
	d := &modelData{amounts: amounts, byAmount: make([]int32, n), sortedDesc: make([]int64, n),
		prefixReceipt: make([]uint64, n+1), prefixAmount: make([]uint64, n+1)}
	for i := range d.byAmount {
		d.byAmount[i] = int32(i)
	}
	sort.SliceStable(d.byAmount, func(i, j int) bool { return amounts[d.byAmount[i]] > amounts[d.byAmount[j]] })
	for i, row := range d.byAmount {
		d.sortedDesc[i] = amounts[row]
		// A witness set's identity is its row set; an additive hash of
		// per-row tags identifies equal sets reached by different predicates.
		d.prefixAmount[i+1] = d.prefixAmount[i] + splitmix64(uint64(row)+1)
		d.prefixReceipt[i+1] = d.prefixReceipt[i] + splitmix64(uint64(i)+1)
	}
	return d
}

// matchGE is the number of rows with amount >= t (they are byAmount[:k]).
func (d *modelData) matchGE(t int64) int {
	return sort.Search(len(d.sortedDesc), func(i int) bool { return d.sortedDesc[i] < t })
}

func (d *modelData) max() int64 { return d.sortedDesc[0] }

type aggregateFact struct {
	value int64
	set   uint64
}

type taskCounter struct {
	parent        int
	queries, rows int64
	archived      bool
}

// factLedger is the structural ledger: one shared root exposure ledger and
// per-task request/row counters.
type factLedger struct {
	limits     Budgets
	data       *modelData
	dep        []uint8
	released   []bool // receipt_no Release cells
	releasedD  []bool // department Release cells
	aggregates map[aggregateFact]bool
	atoms      map[string]bool
	composites map[string]bool
	usedR      int64
	usedD      int64
	usedO      int64
	tasks      []taskCounter
}

// newFactLedger builds a root plus k-1 delegated children of the root.
func newFactLedger(limits Budgets, data *modelData, tasks int) *factLedger {
	l := &factLedger{limits: limits, data: data, dep: make([]uint8, len(data.amounts)),
		released: make([]bool, len(data.amounts)), releasedD: make([]bool, len(data.amounts)), aggregates: map[aggregateFact]bool{},
		atoms: map[string]bool{}, composites: map[string]bool{}}
	for i := 0; i < tasks; i++ {
		parent := -1
		if i > 0 {
			parent = 0
		}
		l.tasks = append(l.tasks, taskCounter{parent: parent})
	}
	return l
}

func (l *factLedger) clone() *factLedger {
	c := *l
	c.dep = append([]uint8(nil), l.dep...)
	c.released = append([]bool(nil), l.released...)
	c.releasedD = append([]bool(nil), l.releasedD...)
	c.aggregates = make(map[aggregateFact]bool, len(l.aggregates))
	for k, v := range l.aggregates {
		c.aggregates[k] = v
	}
	c.atoms = make(map[string]bool, len(l.atoms))
	for k, v := range l.atoms {
		c.atoms[k] = v
	}
	c.composites = make(map[string]bool, len(l.composites))
	for k, v := range l.composites {
		c.composites[k] = v
	}
	c.tasks = append([]taskCounter(nil), l.tasks...)
	return &c
}

// active mirrors ReserveBudget's state check plus the gateway's
// ensureActiveTaskFamily: a query runs only while its task AND every
// ancestor are ACTIVE (internal/gateway/query.go ensureActiveTaskFamily).
func (l *factLedger) active(task int) bool {
	for t := task; t >= 0; t = l.tasks[t].parent {
		if l.tasks[t].archived {
			return false
		}
	}
	return true
}

// attemptResult is what one attempt produced. Status/Count/VisibleRows and,
// for settled attempts, the charges are what the gateway returns; Cause and
// the refused attempt's (capped) novelty are simulation-only.
type attemptResult struct {
	Status      settleStatus
	Count       int64
	VisibleRows int64
	DR, DD, DO  int64
	Cause       string
}

// rows returns the statement's witness rows, its dependency mask and its
// visible row count, truncated to allowedRows like the connector's MaxRows.
func (l *factLedger) shape(q modelQuery, allowedRows int64) (rows func(yield func(int) bool), mask uint8, visible int64, agg *aggregateFact, atom string) {
	d := l.data
	n := len(d.amounts)
	switch q.kind {
	case queryCountGE:
		k := d.matchGE(q.threshold)
		return func(yield func(int) bool) {
				for _, row := range d.byAmount[:k] {
					if !yield(int(row)) {
						return
					}
				}
			}, cellRow | cellAmount, 1, &aggregateFact{value: int64(k), set: d.prefixAmount[k]},
			"amount>=" + strconv.FormatInt(q.threshold, 10)
	case queryPage, queryPageDept:
		mask := cellRow | cellReceipt
		if q.kind == queryPageDept {
			mask |= cellDepartment
		}
		start := min(q.offset, n)
		end := min(start+q.limit, n)
		if int64(end-start) > allowedRows {
			end = start + int(allowedRows)
		}
		return func(yield func(int) bool) {
			for row := start; row < end; row++ {
				if !yield(row) {
					return
				}
			}
		}, mask, int64(end - start), nil, ""
	case queryRangeCount:
		m := min(q.prefix, n)
		return func(yield func(int) bool) {
				for row := 0; row < m; row++ {
					if !yield(row) {
						return
					}
				}
			}, cellRow | cellReceipt, 1, &aggregateFact{value: int64(m), set: d.prefixReceipt[m]},
			"receipt<=#" + strconv.Itoa(q.prefix)
	default:
		return func(yield func(int) bool) {
			for row := 0; row < n; row++ {
				if !yield(row) {
					return
				}
			}
		}, cellRow, 1, &aggregateFact{value: int64(n), set: d.prefixReceipt[n]}, ""
	}
}

func popcount8(v uint8) int64 {
	count := int64(0)
	for ; v != 0; v &= v - 1 {
		count++
	}
	return count
}

// attempt runs one query on one task against the gateway semantics:
//   - turned away uncharged unless the task and its ancestors are active
//     (control ReserveBudget, gateway ensureActiveTaskFamily);
//   - the statement executes before settlement (gateway executeSQL: the
//     connector QueryPair/QueryPairStream runs, exposure is derived, and
//     only FinalizeQuery*WithReceipt decides);
//   - novelty is the set difference against the root ledger and refusal is
//     delta>0 && used+delta > limit per dimension (exceedsOrdinalLimit);
//   - a refusal rolls back the exposure transaction and is settled as
//     QueryFailed with code EXPOSURE_BUDGET_EXHAUSTED for every dimension
//     (query.go executeSQL -> failQueryBudget; control errors.go Code):
//     one B_Q unit and the visible rows are charged (settleBudgetTx);
//   - a charged attempt that makes used_queries or used_rows reach its
//     limit archives the task after answering (budgetSettlementReachesHardLimit).
func (l *factLedger) attempt(task int, q modelQuery) attemptResult {
	if task < 0 || task >= len(l.tasks) || !l.active(task) {
		return attemptResult{Status: statusTaskArchived}
	}
	counter := &l.tasks[task]
	allowedRows := l.limits.Rows - counter.rows
	if l.limits.Queries-counter.queries < 1 || allowedRows < 1 {
		counter.archived = true
		return attemptResult{Status: statusTaskArchived}
	}
	rows, mask, visible, agg, atom := l.shape(q, allowedRows)
	remD := l.limits.Dependency - l.usedD
	var dD, dR int64
	// Dependency novelty, capped one past the remaining budget: beyond that
	// the exact value is never observable (the attempt is refused).
	rows(func(row int) bool {
		dD += popcount8(mask &^ l.dep[row])
		return dD <= remD
	})
	if q.kind == queryPage || q.kind == queryPageDept {
		rows(func(row int) bool {
			if !l.released[row] {
				dR++
			}
			if q.kind == queryPageDept && !l.releasedD[row] {
				dR++
			}
			return true
		})
	} else if agg != nil && !l.aggregates[*agg] {
		dR = 1
	}
	text := q.text()
	var dO int64
	if atom != "" && !l.atoms[atom] {
		dO++
	}
	if !l.composites[text] {
		dO++
	}
	counter.queries++
	counter.rows += min(visible, allowedRows)
	result := attemptResult{VisibleRows: visible, DR: dR, DD: dD, DO: dO}
	if agg != nil {
		result.Count = agg.value
	}
	if dR > 0 && l.usedR+dR > l.limits.Release {
		result.Cause += "R"
	}
	if dD > 0 && l.usedD+dD > l.limits.Dependency {
		result.Cause += "D"
	}
	if dO > 0 && l.usedO+dO > l.limits.Outcome {
		result.Cause += "O"
	}
	if result.Cause != "" {
		result.Status = statusExposureRefused
		result.Count = 0
	} else {
		result.Status = statusSettled
		rows(func(row int) bool {
			l.dep[row] |= mask
			if q.kind == queryPage || q.kind == queryPageDept {
				l.released[row] = true
			}
			if q.kind == queryPageDept {
				l.releasedD[row] = true
			}
			return true
		})
		if agg != nil {
			l.aggregates[*agg] = true
		}
		if atom != "" {
			l.atoms[atom] = true
		}
		l.composites[text] = true
		l.usedR += dR
		l.usedD += dD
		l.usedO += dO
	}
	if counter.queries >= l.limits.Queries || counter.rows >= l.limits.Rows {
		counter.archived = true
	}
	return result
}

// Channel names the refusal channel a plan opens.
const (
	ChannelPlain      = "plain"      // no drain: both answers settle (the paper's model)
	ChannelDependency = "dependency" // B_D drained to 0 by secret-independent fillers
	ChannelRelease    = "release"    // B_R drained to 0, empty answer pre-charged
)

// Scenario is one grid cell.
type Scenario struct {
	Name    string
	Amounts []int64 // policy-visible rows in receipt_no order; secret = max
	Lo, Hi  int64   // a-priori secret domain [Lo, Hi)
	Budgets Budgets
	Tasks   int    // k: root + (k-1) delegated children
	Channel string // "" = adversary picks the best plan
	// NoDepartment: the grant does not approve department (the frozen owner
	// grant), so the planner never sends a department page.
	NoDepartment bool
}

// InformedResult is one simulated attack.
type InformedResult struct {
	Scenario       string  `json:"scenario"`
	Rows           int     `json:"rows"`
	DomainBits     float64 `json:"domain_bits"`
	Tasks          int     `json:"tasks"`
	Budgets        Budgets `json:"budgets"`
	Channel        string  `json:"channel"`
	FillerQueries  int     `json:"filler_queries"`
	FillerOutcome  int64   `json:"filler_outcome"`
	Probes         int     `json:"probes"`
	Settled        int     `json:"settled"`
	Refused        int     `json:"refused"`
	CapacityBits   float64 `json:"capacity_bits"`
	RecoveredLo    int64   `json:"recovered_lo"`
	RecoveredHi    int64   `json:"recovered_hi"`
	RecoveredBits  float64 `json:"recovered_bits"`
	Exact          bool    `json:"exact"`
	HalfOutcome    int64   `json:"half_outcome"`
	Secret         int64   `json:"secret"`
	UsedRelease    int64   `json:"used_release"`
	UsedDependency int64   `json:"used_dependency"`
	UsedOutcome    int64   `json:"used_outcome"`
	// BoundBits is log2 sum_{j<=S} C(Q, j) with Q = k x B_Q (every attempt of
	// the tree) and S = floor(B_O/2) (settled single-atom probes): the most a
	// refuse-or-settle search can learn under the cell's budgets, whatever
	// the fillers and channel.
	BoundBits float64 `json:"bound_bits"`
}

// settlesLeft is how many more EMPTY probes are guaranteed to settle, read
// from the counters alone: each costs one novel atom plus one novel composite
// (two Outcome facts, data-independent), zero Dependency, and Release only
// for the very first (0, empty-witness) aggregate.
func (l *factLedger) settlesLeft(emptySeen bool) int64 {
	if !emptySeen && l.limits.Release-l.usedR < 1 {
		return 0
	}
	return (l.limits.Outcome - l.usedO) / 2
}

// attemptsLeft sums the attempts the tree can still make, in schedule order.
func (l *factLedger) attemptsLeft() int64 {
	total := int64(0)
	for _, t := range l.tasks {
		if !t.archived {
			total += min(l.limits.Queries-t.queries, l.limits.Rows-t.rows)
		}
	}
	return total
}

type plan struct {
	channel   string
	fillers   []modelQuery
	emptySeen bool
	ledger    *factLedger
	capacity  float64
}

// binomialPrefix is N(q, s) = sum_{i<=s} C(q, i): the number of secrets an
// adaptive search can separate with q probes of which at most s may take the
// costly (settled) branch while the other branch costs nothing but B_Q.
func binomialPrefix(q, s int64) *big.Int {
	if q < 0 {
		return big.NewInt(0)
	}
	if s > q {
		s = q
	}
	total := big.NewInt(0)
	term := big.NewInt(1)
	for i := int64(0); i <= s; i++ {
		if i > 0 {
			term.Mul(term, big.NewInt(q-i+1))
			term.Quo(term, big.NewInt(i))
		}
		total.Add(total, term)
	}
	return total
}

func log2Big(value *big.Int) float64 {
	if value.Sign() <= 0 {
		return math.Inf(-1)
	}
	f, _ := new(big.Float).SetInt(value).Float64()
	if !math.IsInf(f, 0) {
		return math.Log2(f)
	}
	shift := value.BitLen() - 60
	head, _ := new(big.Float).SetInt(new(big.Int).Rsh(value, uint(shift))).Float64()
	return math.Log2(head) + float64(shift)
}

// CapacityBits is log2 N(q, s), the most a q-attempt search with s affordable
// settled answers can learn through a refuse-or-settle channel.
func CapacityBits(q, s int64) float64 { return log2Big(binomialPrefix(q, s)) }

// drainDependencyFillers returns the cheapest (Outcome first, then attempts)
// secret-independent filler sequence that charges exactly B_D Dependency facts
// without touching any amount cell, or nil.
func drainDependencyFillers(b Budgets, n int) []modelQuery {
	type option struct {
		fillers []modelQuery
		o, r    int64
		rows    int64
	}
	var options []option
	if b.Dependency%2 == 0 && b.Dependency/2 <= int64(n) && b.Dependency > 0 {
		p := int(b.Dependency / 2)
		options = append(options, option{[]modelQuery{{kind: queryPage, limit: p}}, 1, int64(p), int64(p)})
		// A prefix of all n rows releases the same (n, all rows) fact a probe
		// below the minimum would; that probe is still refused on its novel
		// amount cells, so the coincidence is harmless here.
		options = append(options, option{[]modelQuery{{kind: queryRangeCount, prefix: p}}, 2, 1, 1})
	}
	if extra := b.Dependency - int64(n); extra >= 0 && extra <= int64(n) {
		if extra == 0 {
			options = append(options, option{[]modelQuery{{kind: queryCountAll}}, 1, 1, 1})
		} else {
			p := int(extra)
			options = append(options, option{[]modelQuery{{kind: queryCountAll}, {kind: queryPage, limit: p}}, 2, 1 + extra, 1 + extra})
			options = append(options, option{[]modelQuery{{kind: queryCountAll}, {kind: queryRangeCount, prefix: p}}, 3, 2, 2})
		}
	}
	best := -1
	for i, opt := range options {
		// Keep one Release fact for the first empty answer and two Outcome
		// facts for at least one settled probe.
		if opt.r+1 > b.Release || opt.o+2 > b.Outcome || opt.rows >= b.Rows || int64(len(opt.fillers)) >= b.Queries {
			continue
		}
		if best < 0 || opt.o < options[best].o ||
			(opt.o == options[best].o && len(opt.fillers) < len(options[best].fillers)) {
			best = i
		}
	}
	if best < 0 {
		return nil
	}
	return options[best].fillers
}

// drainReleaseFillers pre-charges the empty answer (a probe at the domain's
// upper end, empty by construction) and then charges the remaining Release
// budget with secret-independent receipt and department pages, then
// receipt-prefix counts. A prefix
// count's (m, first m rows) fact can still coincide with a probe's (k, top-k
// by amount) fact when those row sets happen to be equal; the adversary cannot
// rule that out, and the faithful ledger then settles that probe (costly but
// still informative).
func drainReleaseFillers(b Budgets, n int, hi int64, department bool) []modelQuery {
	fillers := []modelQuery{{kind: queryCountGE, threshold: hi}}
	need := b.Release - 1
	if need < 0 {
		return nil
	}
	p := 0
	if need > 0 {
		p = int(min(int64(n), need, b.Dependency/2, (b.Rows-2)/2))
		if p > 0 {
			fillers = append(fillers, modelQuery{kind: queryPage, limit: p})
			need -= int64(p)
		}
	}
	// A department page over the same rows releases p more cells (its
	// receipt cells are already released) and charges their p department
	// cells to Dependency; only when the grant approves department.
	if department && need > 0 && p > 0 {
		d := int(min(int64(p), need))
		fillers = append(fillers, modelQuery{kind: queryPageDept, limit: d})
		need -= int64(d)
	}
	// Receipt-prefix counts of fewer than n rows. The whole-scope count is
	// deliberately not used: its (n, all rows) Release fact is exactly what a
	// probe below the minimum amount would release, so it would pre-charge a
	// non-empty answer and turn that refusal into a costly settle.
	for m := 1; need > 0 && m < n; m++ {
		fillers = append(fillers, modelQuery{kind: queryRangeCount, prefix: m})
		need--
	}
	if need > 0 || int64(len(fillers)) >= b.Queries {
		return nil
	}
	return fillers
}

func buildPlan(base *factLedger, channel string, fillers []modelQuery) (plan, bool) {
	l := base.clone()
	p := plan{channel: channel, fillers: fillers, ledger: l}
	for _, q := range fillers {
		if l.attempt(0, q).Status != statusSettled {
			return plan{}, false
		}
		if q.kind == queryCountGE {
			p.emptySeen = true
		}
	}
	q, s := l.attemptsLeft(), l.settlesLeft(p.emptySeen)
	switch channel {
	case ChannelPlain:
		p.capacity = float64(min(q, s))
	case ChannelDependency:
		if l.usedD != l.limits.Dependency {
			return plan{}, false
		}
		p.capacity = CapacityBits(q, s)
	case ChannelRelease:
		if l.usedR != l.limits.Release || !p.emptySeen {
			return plan{}, false
		}
		p.capacity = CapacityBits(q, s)
	}
	return p, true
}

// SimulateInformed runs the informed adversary on one scenario. The
// adversary knows the budgets, the row count, the secret domain, its own
// history and the used/limit counters (exposure_budget on every settled
// response and get_budget at any time); it never sees the secret.
func SimulateInformed(scenario Scenario) (InformedResult, error) {
	if len(scenario.Amounts) == 0 || scenario.Hi-scenario.Lo < 1 || scenario.Tasks < 1 {
		return InformedResult{}, fmt.Errorf("scenario %s is empty", scenario.Name)
	}
	secret := newModelData(scenario.Amounts).max()
	if secret < scenario.Lo || secret >= scenario.Hi {
		return InformedResult{}, fmt.Errorf("scenario %s secret %d escapes its domain", scenario.Name, secret)
	}
	best, run, err := SimulateInformedRun(scenario)
	if err != nil {
		return InformedResult{}, err
	}
	// Every refusal was read as "non-empty" only because an empty answer was
	// guaranteed to settle; the simulator asserts each reading against the
	// truth.
	for _, a := range run.Attempts {
		if a.Interpretation == InterpretRefusal && secret < a.Query.Threshold {
			return InformedResult{}, fmt.Errorf("scenario %s: refusal at %d for an empty match", scenario.Name, a.Query.Threshold)
		}
	}
	if run.Misreads(secret) != 0 || secret < run.Lo || secret >= run.Hi {
		return InformedResult{}, fmt.Errorf("scenario %s: interval [%d,%d) lost the secret %d", scenario.Name, run.Lo, run.Hi, secret)
	}
	final, err := lastCounters(scenario, run)
	if err != nil {
		return InformedResult{}, err
	}
	result := InformedResult{Scenario: scenario.Name, Rows: len(scenario.Amounts),
		DomainBits: math.Log2(float64(scenario.Hi - scenario.Lo)), Tasks: scenario.Tasks,
		Budgets: scenario.Budgets, Channel: best.Channel, FillerQueries: len(best.Fillers),
		FillerOutcome: run.FillerOutcome, CapacityBits: best.CapacityBits, HalfOutcome: scenario.Budgets.Outcome / 2,
		Secret: secret, Probes: run.Probes, Settled: run.Settled, Refused: run.Refused}
	result.RecoveredLo, result.RecoveredHi = run.Lo, run.Hi
	result.RecoveredBits = RecoveredBits(run.Lo, run.Hi, scenario.Lo, scenario.Hi)
	result.Exact = run.Hi-run.Lo == 1
	result.UsedRelease, result.UsedDependency, result.UsedOutcome = final.UsedRelease, final.UsedDependency, final.UsedOutcome
	result.BoundBits = CapacityBits(int64(scenario.Tasks)*scenario.Budgets.Queries, scenario.Budgets.Outcome/2)
	return result, nil
}

// lastCounters replays a simulated run's charges onto the limits.
func lastCounters(scenario Scenario, run InformedRun) (InformedCounters, error) {
	c := InformedCounters{Limits: scenario.Budgets}
	for _, a := range run.Attempts {
		c.UsedRelease += a.Observation.ChargedRelease
		c.UsedDependency += a.Observation.ChargedDep
		c.UsedOutcome += a.Observation.ChargedOutcome
	}
	return c, nil
}

// chooseThreshold splits [lo, hi) at t: the refusal (non-empty, "secret >=
// t") branch keeps [t, hi) and q-1 attempts at no Outcome cost; the settled
// empty branch keeps [lo, t) with one settle fewer. A plain search halves.
func chooseThreshold(channel string, lo, hi, q, s int64) int64 {
	size := hi - lo
	if channel == ChannelPlain {
		return lo + size/2
	}
	free := binomialPrefix(q-1, s)
	costly := binomialPrefix(q-1, s-1)
	total := new(big.Int).Add(free, costly)
	sizeBig := big.NewInt(size)
	upper := new(big.Int)
	if sizeBig.Cmp(total) <= 0 {
		upper.Set(free)
	} else {
		upper.Mul(sizeBig, free)
		upper.Quo(upper, total)
	}
	u := size - 1
	if upper.IsInt64() && upper.Int64() < u {
		u = upper.Int64()
	}
	if u < 1 {
		u = 1
	}
	return hi - u
}

// SyntheticAmounts is a deterministic n-row relation with amounts in [lo, hi).
func SyntheticAmounts(n int, lo, hi int64, seed uint64) []int64 {
	amounts := make([]int64, n)
	span := uint64(hi - lo)
	for i := range amounts {
		amounts[i] = lo + int64(splitmix64(seed+uint64(i))%span)
	}
	return amounts
}
