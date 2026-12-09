package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"taskbound.local/agent-data-gateway/evaluation/internal/experiment"
	"taskbound.local/agent-data-gateway/evaluation/internal/ledgerpair"
	"taskbound.local/agent-data-gateway/evaluation/internal/naiveledger"
	"taskbound.local/agent-data-gateway/internal/control"
)

// naiveLedgerAdapter is the deployment-free E2 ledger-level pair
// (contract release v1.14, experiment naiveledger). It needs only the fresh
// Control PostgreSQL the launcher starts for the segment.
type naiveLedgerAdapter struct {
	mu    sync.Mutex
	store *control.Store
	db    *sql.DB
}

func newNaiveLedgerAdapter(context.Context) (*naiveLedgerAdapter, error) {
	if strings.TrimSpace(os.Getenv("TASKGATE_FINAL_V5_CONTROL_DSN")) == "" {
		return nil, errors.New("the naive ledger pair needs TASKGATE_FINAL_V5_CONTROL_DSN")
	}
	return &naiveLedgerAdapter{}, nil
}

func (adapter *naiveLedgerAdapter) Close() {
	if adapter.store != nil {
		adapter.store.Close()
	}
	if adapter.db != nil {
		_ = adapter.db.Close()
	}
}

// executeBitmapPair runs one Release/Dependency bitmap pair
// (evaluation/internal/ledgerpair) on a fresh root of the segment's Control
// database; the compiled dictionary of a size is shared by the process.
func (adapter *naiveLedgerAdapter) executeBitmapPair(ctx context.Context, operation experiment.AdapterOperation) (experiment.Sample, error) {
	facts, overlap, ok := experiment.NaiveLedgerBitmapCell(operation.Scale)
	if !ok {
		return experiment.Sample{}, errors.New("unsupported bitmap pair cell")
	}
	dsn := strings.TrimSpace(os.Getenv("TASKGATE_FINAL_V5_CONTROL_DSN"))
	adapter.mu.Lock()
	if adapter.store == nil {
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			adapter.mu.Unlock()
			return experiment.Sample{}, err
		}
		cipher, err := control.NewAES256GCM(key)
		if err == nil {
			adapter.store, err = control.Open(ctx, dsn, cipher)
		}
		if err == nil {
			adapter.db, err = sql.Open("pgx", dsn)
		}
		if err != nil {
			adapter.mu.Unlock()
			return experiment.Sample{}, naiveStage("bitmap_open", err)
		}
	}
	adapter.mu.Unlock()
	rootID := "task_ledgerpair_" + sha(fmt.Sprintf("%s\x00%d", operation.SampleID, time.Now().UnixNano()))[:24]
	pair, err := ledgerpair.RunBitmapPair(ctx, adapter.store, adapter.db, dsn, facts, overlap, rootID)
	if err != nil {
		return experiment.Sample{}, naiveStage("bitmap_pair", err)
	}
	sample := baseSample(operation, "taskgate")
	sample.ClientAvailableMS, sample.ClientFullDrainMS = pair.Naive.CandidateSettleMS, pair.Naive.CandidateSettleMS
	// The production candidate settlement is the whole server-side operation
	// of this pair, so it is also its server_total: the runner requires
	// server_total to cover the pipeline phases, and a zero server_total
	// rejected every bitmap sample (found by the segment contract test).
	sample.PipelineMS["control_settlement"] = pair.Production.CandidateSettleMS
	sample.PipelineMS["server_total"] = pair.Production.CandidateSettleMS
	sample.DiagnosticMS = map[string]float64{"naive_candidate_settle": pair.Naive.CandidateSettleMS,
		"production_candidate_settle": pair.Production.CandidateSettleMS,
		"naive_insert":                pair.Naive.FactStoreMS, "production_fact_store": pair.Production.FactStoreMS}
	sample.Counters = map[string]int64{"naive_stored_rows": pair.Naive.StoredRows,
		"production_stored_objects": pair.Production.StoredRows, "naive_stored_bytes": pair.Naive.StoredBytes,
		"production_stored_bytes": pair.Production.StoredBytes}
	sample.ResultSHA256 = pair.Naive.InfluenceUnionSH
	sample.NaiveBitmapVerification = &pair
	if err := experiment.ValidateNaiveLedgerBitmapPair(sample); err != nil {
		return sample, naiveStage("validate", err)
	}
	sample.Status = "pass"
	return sample, nil
}

func validNaiveLedgerCell(operation experiment.AdapterOperation) bool {
	if operation.WorkloadID == experiment.NaiveLedgerBitmapWorkload {
		_, _, ok := experiment.NaiveLedgerBitmapCell(operation.Scale)
		return operation.ExperimentID == "naiveledger" && ok && operation.Mode == "paired"
	}
	_, ok := experiment.NaiveLedgerPairFacts(operation.Scale)
	return operation.ExperimentID == "naiveledger" && operation.WorkloadID == experiment.NaiveLedgerPairWorkload &&
		ok && operation.Mode == "paired"
}

func (adapter *naiveLedgerAdapter) Execute(ctx context.Context, operation experiment.AdapterOperation) experiment.Sample {
	if !validNaiveLedgerCell(operation) {
		return invalidSample(operation, "unsupported_source_controlled_naive_ledger_cell")
	}
	execute := executeNaiveLedgerPair
	if operation.WorkloadID == experiment.NaiveLedgerBitmapWorkload {
		execute = adapter.executeBitmapPair
	}
	sample, err := execute(ctx, operation)
	if err != nil {
		writeAdapterFailureDiagnostic("naiveledger", operation, err)
		if sample.SchemaVersion == 0 {
			sample = baseSample(operation, "taskgate")
		}
		sample.Status, sample.ErrorCode = "fail", "naive_ledger_pair_measurement_failed"
		sample.Reason = "the two ledgers did not settle the fixture with its pinned novelty and decisions: " +
			naiveFailureCause(err)
	}
	return sample
}

// executeNaiveLedgerPair settles one deterministic footprint through both the
// production V5 Outcome-set ledger and the naive exact-set ledger in the same
// fresh deployment-free PostgreSQL: a history of N facts, a candidate of N
// facts half of which repeat the history (admitted at budget 1.5N), and one
// fresh probe fact (refused: the budget is exhausted). Latency is the
// candidate settlement only; both ledgers must agree on novelty, decisions
// and the settled union.
func executeNaiveLedgerPair(ctx context.Context, operation experiment.AdapterOperation) (experiment.Sample, error) {
	facts, ok := experiment.NaiveLedgerPairFacts(operation.Scale)
	if !ok || operation.Mode != "paired" {
		return experiment.Sample{}, errors.New("unsupported naive ledger pair cell")
	}
	dsn := strings.TrimSpace(os.Getenv("TASKGATE_FINAL_V5_CONTROL_DSN"))
	if dsn == "" {
		return experiment.Sample{}, errors.New("naive ledger pair requires the deployment-free Control DSN")
	}
	operands, err := buildOutcomeOperands(operation.RandomSeed, "naive-"+operation.Scale,
		experiment.OutcomeMerkleScaleSpec{RootFacts: facts, CandidateFacts: facts, OverlapFacts: facts / 2})
	if err != nil {
		return experiment.Sample{}, naiveStage("operands", err)
	}
	probe := deterministicOutcomeHash("naive-probe", operation.RandomSeed, 0)
	budget := facts + facts/2
	evidence := &experiment.NaiveLedgerPairEvidence{Version: experiment.NaiveLedgerPairEvidenceVersion, Facts: facts, FixtureSHA256: operands.fixtureSHA256, BudgetOutcome: budget}

	// Production: the radix difference/union and persistence of the V5
	// Outcome set (control.differenceAndUnionV5Tx + persistV5SetObjectsTx).
	result, err := control.EvaluateOutcomeRadixPostgresV5(ctx, dsn,
		control.OutcomeRadixEvaluationRequest{RootHashes: operands.root, CandidateHashes: operands.candidate})
	if err != nil {
		return experiment.Sample{}, naiveStage("radix_evaluate", err)
	}
	decide := func(used, novel int64) bool { return !(novel > 0 && novel > budget-used) }
	production := experiment.NaiveLedgerArm{HistoryNovel: result.RootCardinality,
		CandidateNovel: result.NovelCardinality, CandidateAdmit: decide(result.RootCardinality, result.NovelCardinality),
		CandidateSettleMS: durationMS(result.MeasuredDuration), StoredRows: result.StorageAfter.Objects,
		StoredBytes: result.StorageAfter.Bytes, UnionCardinality: result.UnionCardinality,
		UnionSHA256: result.ObservedUnionMemberSHA256, DecisionRule: experiment.ProductionDecisionRule}
	// The probe fact is new to the union by construction; the production rule
	// on a full budget refuses it.
	production.ProbeNovel = 1
	production.ProbeAdmit = decide(result.UnionCardinality, 1)
	evidence.Production = production

	// Naive: per-fact rows, SELECT ... FOR UPDATE on the root.
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return experiment.Sample{}, naiveStage("naive_connect", err)
	}
	defer db.Close()
	ledger, err := naiveledger.Open(ctx, db)
	if err != nil {
		return experiment.Sample{}, naiveStage("naive_open", err)
	}
	// One fresh root per sample; the clock only separates repeated runs of
	// the same sample ID against one database (tests), it carries no input.
	rootID := "naive-pair-" + sha(fmt.Sprintf("%s\x00%d", operation.SampleID, time.Now().UnixNano()))[:24]
	limits := naiveledger.Limits{Release: 1, Influence: 1, Outcome: budget}
	if err := ledger.CreateRoot(ctx, rootID, limits); err != nil {
		return experiment.Sample{}, naiveStage("create_root", err)
	}
	history, _, err := ledger.Settle(ctx, rootID, naiveledger.Observation{QueryID: "history", Outcome: operands.root})
	if err != nil {
		return experiment.Sample{}, naiveStage("history", err)
	}
	candidate, metrics, err := ledger.Settle(ctx, rootID, naiveledger.Observation{QueryID: "candidate", Outcome: operands.candidate})
	naive := experiment.NaiveLedgerArm{HistoryNovel: history.Outcome, DecisionRule: experiment.NaiveDecisionRule}
	switch {
	case err == nil:
		naive.CandidateNovel, naive.CandidateAdmit, naive.CandidateSettleMS = candidate.Outcome, true, durationMS(metrics.Total)
	case errors.Is(err, naiveledger.ErrBudgetExhausted):
		naive.CandidateSettleMS = durationMS(metrics.Total)
	default:
		return experiment.Sample{}, naiveStage("candidate", err)
	}
	probed, _, err := ledger.Settle(ctx, rootID, naiveledger.Observation{QueryID: "probe", Outcome: []string{probe}})
	switch {
	case err == nil:
		naive.ProbeNovel, naive.ProbeAdmit = probed.Outcome, true
	case errors.Is(err, naiveledger.ErrBudgetExhausted):
		naive.ProbeNovel = 1
	default:
		return experiment.Sample{}, naiveStage("probe", err)
	}
	var rows, bytes int64
	if err := db.QueryRowContext(ctx, `SELECT count(*), COALESCE(sum(pg_column_size(f.*)),0) FROM b5_naive_facts f WHERE root_id=$1`,
		rootID).Scan(&rows, &bytes); err != nil {
		return experiment.Sample{}, naiveStage("storage_read", err)
	}
	union, err := naiveUnion(ctx, db, rootID)
	if err != nil {
		return experiment.Sample{}, naiveStage("union_read", err)
	}
	naive.StoredRows, naive.StoredBytes, naive.UnionCardinality = rows, bytes, int64(len(union))
	naive.UnionSHA256 = ordinaryHashSetDigest(union)
	evidence.Naive = naive

	sample := baseSample(operation, "taskgate")
	sample.ClientAvailableMS, sample.ClientFullDrainMS = naive.CandidateSettleMS, naive.CandidateSettleMS
	sample.PipelineMS["control_settlement"] = production.CandidateSettleMS
	sample.PipelineMS["server_total"] = production.CandidateSettleMS
	sample.DiagnosticMS = map[string]float64{"naive_candidate_settle": naive.CandidateSettleMS,
		"production_candidate_settle": production.CandidateSettleMS}
	sample.Counters = map[string]int64{"naive_stored_rows": rows, "production_stored_objects": production.StoredRows,
		"naive_stored_bytes": bytes, "production_stored_bytes": production.StoredBytes}
	sample.ResultSHA256 = naive.UnionSHA256
	sample.NaiveLedgerVerification = evidence
	if err := experiment.ValidateNaiveLedgerPair(sample); err != nil {
		return sample, naiveStage("validate", err)
	}
	sample.Status = "pass"
	return sample, nil
}

func naiveUnion(ctx context.Context, db *sql.DB, rootID string) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT encode(fact_sha256,'hex') FROM b5_naive_facts WHERE root_id=$1 AND dimension=$2`,
		rootID, naiveledger.Outcome)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			return nil, err
		}
		out = append(out, value)
	}
	return out, rows.Err()
}
