package experiment

import (
	"errors"
	"fmt"
	"strings"
)

// NaiveLedgerPairWorkload is the v1.14 E2 ledger-level comparison: the naive
// exact-set ledger (evaluation/internal/naiveledger, one row per root x
// dimension x fact) and the production V5 Outcome-set ledger
// (control.EvaluateOutcomeRadixPostgresV5: radix difference/union and
// persistence) settle the same footprints in one fresh deployment-free
// PostgreSQL (experiment and segment naiveledger).
const NaiveLedgerPairWorkload = "naive-ledger-pair"

// NaiveLedgerPairEvidenceVersion names the wire contract.
const NaiveLedgerPairEvidenceVersion = "taskgate-final-v5-naive-ledger-pair-evidence-v1"

// NaiveLedgerPairFacts resolves a cell scale to its footprint size N.
func NaiveLedgerPairFacts(scale string) (int64, bool) {
	switch scale {
	case "1e4":
		return 10000, true
	case "1e5":
		return 100000, true
	case "1e6":
		return 1000000, true
	}
	return 0, false
}

// NaiveLedgerArm is one ledger's settlement of the same three operations: a
// history of N facts, a candidate of N facts half of which are in the history
// (budget exactly history + novel: admitted), and one fresh probe fact (the
// budget is then exhausted: refused).
type NaiveLedgerArm struct {
	HistoryNovel      int64   `json:"history_novel"`
	CandidateNovel    int64   `json:"candidate_novel"`
	CandidateAdmit    bool    `json:"candidate_admitted"`
	ProbeNovel        int64   `json:"probe_novel"`
	ProbeAdmit        bool    `json:"probe_admitted"`
	CandidateSettleMS float64 `json:"candidate_settle_ms"`
	StoredRows        int64   `json:"stored_rows"`
	StoredBytes       int64   `json:"stored_bytes"`
	UnionCardinality  int64   `json:"union_cardinality"`
	UnionSHA256       string  `json:"union_sha256"`
	DecisionRule      string  `json:"decision_rule"`
}

// NaiveLedgerPairEvidence is one paired sample.
type NaiveLedgerPairEvidence struct {
	Version       string         `json:"version"`
	Facts         int64          `json:"facts"`
	FixtureSHA256 string         `json:"fixture_sha256"`
	BudgetOutcome int64          `json:"budget_outcome"`
	Production    NaiveLedgerArm `json:"production"`
	Naive         NaiveLedgerArm `json:"naive"`
}

// Decision rules recorded per arm.
const (
	NaiveDecisionRule      = "naiveledger.Settle: refuse iff used + novel > max in any dimension (transaction rolled back)"
	ProductionDecisionRule = "control exceedsOrdinalLimit applied to the production radix novelty: refuse iff novel > 0 and novel > max - used"
)

// ValidateNaiveLedgerPair is the fail-closed gate of one paired sample: both
// ledgers must reproduce the fixture's novelty and decisions and settle the
// same union; latency and storage are measurements, not checks.
func ValidateNaiveLedgerPair(sample Sample) error {
	facts, ok := NaiveLedgerPairFacts(sample.Scale)
	pair := sample.NaiveLedgerVerification
	if sample.ExperimentID != "naiveledger" || sample.WorkloadID != NaiveLedgerPairWorkload || !ok ||
		pair == nil || pair.Version != NaiveLedgerPairEvidenceVersion || sample.Mode != "paired" ||
		sample.System != "taskgate" || sample.TaskGateAcceptanceV3 != nil || pair.Facts != facts ||
		!validSHA256(pair.FixtureSHA256) {
		return errors.New("naive ledger pair identity is invalid")
	}
	half := facts / 2
	if pair.BudgetOutcome != facts+half {
		return errors.New("naive ledger pair budget is not history + candidate novelty")
	}
	for name, arm := range map[string]NaiveLedgerArm{"production": pair.Production, "naive": pair.Naive} {
		if arm.HistoryNovel != facts || arm.CandidateNovel != half || !arm.CandidateAdmit ||
			arm.ProbeNovel != 1 || arm.ProbeAdmit || arm.UnionCardinality != facts+half ||
			!(arm.CandidateSettleMS > 0) || arm.StoredRows < 1 || arm.StoredBytes < 1 || !validSHA256(arm.UnionSHA256) {
			return fmt.Errorf("naive ledger pair %s arm disagrees with the fixture's novelty and decisions", name)
		}
	}
	if pair.Production.DecisionRule != ProductionDecisionRule || pair.Naive.DecisionRule != NaiveDecisionRule {
		return errors.New("naive ledger pair decision rules are not the declared ones")
	}
	if pair.Production.UnionSHA256 != pair.Naive.UnionSHA256 {
		return errors.New("the two ledgers settled different unions")
	}
	return nil
}

// The bitmap-ledger pair (Release/Dependency, v1.14 C3): the production V5
// settlement through the Gateway's Control entry point against a compiled
// ordinal dictionary, paired with the naive ledger on the same facts.
const NaiveLedgerBitmapWorkload = "naive-ledger-bitmap-v1"

// NaiveLedgerBitmapCell resolves a bitmap-pair scale (1e4-o0 ... 1e6-o100).
func NaiveLedgerBitmapCell(scale string) (int64, int, bool) {
	var facts int64
	var overlap int
	switch {
	case strings.HasPrefix(scale, "1e4-"):
		facts = 10000
	case strings.HasPrefix(scale, "1e5-"):
		facts = 100000
	case strings.HasPrefix(scale, "1e6-"):
		facts = 1000000
	default:
		return 0, 0, false
	}
	switch strings.TrimPrefix(scale[3:], "-") {
	case "o0":
		overlap = 0
	case "o100":
		overlap = 100
	default:
		return 0, 0, false
	}
	return facts, overlap, true
}

// ValidateNaiveLedgerBitmapPair is the fail-closed gate of one bitmap pair.
func ValidateNaiveLedgerBitmapPair(sample Sample) error {
	facts, overlap, ok := NaiveLedgerBitmapCell(sample.Scale)
	pair := sample.NaiveBitmapVerification
	if sample.ExperimentID != "naiveledger" || sample.WorkloadID != NaiveLedgerBitmapWorkload || !ok ||
		pair == nil || sample.Mode != "paired" || sample.System != "taskgate" || sample.TaskGateAcceptanceV3 != nil ||
		pair.Facts != facts || pair.OverlapPercent != overlap || pair.Limit != facts+facts*int64(100-overlap)/100 {
		return errors.New("naive bitmap-ledger pair identity is invalid")
	}
	return pair.Check()
}

// ValidateNaiveLedgerSample dispatches on the naiveledger workload.
func ValidateNaiveLedgerSample(sample Sample) error {
	if sample.WorkloadID == NaiveLedgerBitmapWorkload {
		if sample.NaiveLedgerVerification != nil {
			return errors.New("a bitmap pair must not carry Outcome-radix evidence")
		}
		return ValidateNaiveLedgerBitmapPair(sample)
	}
	if sample.NaiveBitmapVerification != nil {
		return errors.New("an Outcome-radix pair must not carry bitmap evidence")
	}
	return ValidateNaiveLedgerPair(sample)
}
