// Package ledgerpair pairs the production V5 exposure ledger with the naive
// exact-set ledger (evaluation/internal/naiveledger) on identical fact sets,
// at ledger level (author decision: not a Gateway backend). This file is the
// Release/Dependency side: the bitmap ledger the paper's scale claim is about,
// settled through the Control entry point the Gateway uses
// (Store.FinalizeOrdinalQueryMeasuredWithReceipt -> settleV5ExposureMeasuredTx),
// against a real compiled ordinal snapshot dictionary.
package ledgerpair

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"taskbound.local/agent-data-gateway/evaluation/internal/naiveledger"
	"taskbound.local/agent-data-gateway/internal/control"
	"taskbound.local/agent-data-gateway/internal/exposure"
	"taskbound.local/agent-data-gateway/internal/ordinal"
)

// fixtureDigest stands for the Catalog, datasource schema, manifest and
// grant digests the reservation and the grant must agree on; this harness
// has no Catalog, so one fixed digest binds them (as the Control tests do).
var fixtureDigest = strings.Repeat("a", 64)

const (
	fixtureDatasource = "taskgate-ledgerpair"
	fixtureNamespace  = "ledgerpair.facts"
	fixtureField      = "amount"
	// OutcomeLimit leaves room for the one composite per settled query.
	outcomeLimit = 16
)

// BitmapArm is one ledger's settlement of the three operations.
type BitmapArm struct {
	HistoryNovelRelease   int64   `json:"history_novel_release"`
	HistoryNovelInfluence int64   `json:"history_novel_influence"`
	CandidateNovelRelease int64   `json:"candidate_novel_release"`
	CandidateNovelInfl    int64   `json:"candidate_novel_influence"`
	CandidateAdmit        bool    `json:"candidate_admitted"`
	ProbeAdmit            bool    `json:"probe_admitted"`
	CandidateSettleMS     float64 `json:"candidate_settle_ms"`
	// FactStoreMS is the production ledger's exposure fact-store phase of the
	// candidate settlement (FinalizeQueryMetrics.ExposureFactStore); the naive
	// arm reports its insert phase.
	FactStoreMS      float64 `json:"fact_store_ms"`
	UsedRelease      int64   `json:"used_release"`
	UsedInfluence    int64   `json:"used_influence"`
	StoredRows       int64   `json:"stored_rows"`
	StoredBytes      int64   `json:"stored_bytes"`
	ReleaseUnionSHA  string  `json:"release_union_sha256"`
	InfluenceUnionSH string  `json:"influence_union_sha256"`
}

// BitmapPair is one paired sample.
type BitmapPair struct {
	Facts          int64     `json:"facts"`
	OverlapPercent int       `json:"overlap_percent"`
	Limit          int64     `json:"limit"`
	Production     BitmapArm `json:"production"`
	Naive          BitmapArm `json:"naive"`
}

// fixture is one compiled dictionary of 2N+1 rows, shared by every sample of
// one size in one process: rows [0,N) are the history, [N,2N) the disjoint
// candidate, row 2N the probe.
type fixture struct {
	facts       int64
	index       *ordinal.Dictionary
	setDigest   string
	rows, cells []ordinal.FactRef
	rowHex      []string
	cellHex     []string
}

var (
	fixtureMu sync.Mutex
	fixtures  = map[string]*fixture{}
)

func entityKey(row int64) string { return fmt.Sprintf("ledgerpair|row|%010d", row) }

func loadFixture(ctx context.Context, store *control.Store, db *sql.DB, dsn string, facts int64) (*fixture, error) {
	key := fmt.Sprintf("%s|%d", dsn, facts)
	fixtureMu.Lock()
	defer fixtureMu.Unlock()
	if cached := fixtures[key]; cached != nil {
		return cached, nil
	}
	total := 2*facts + 1
	rows := make([]ordinal.SnapshotRow, total)
	for index := int64(0); index < total; index++ {
		rows[index] = ordinal.SnapshotRow{EntityKey: entityKey(index), Values: map[string]any{fixtureField: index + 1}}
	}
	index, err := ordinal.CompileSnapshot(ordinal.SnapshotSpec{SourceID: fixtureDatasource,
		SourceNamespace: fixtureNamespace, Snapshot: fmt.Sprintf("ledgerpair-%d", facts),
		SchemaDigest: fixtureDigest, Fields: []ordinal.SnapshotField{{Name: fixtureField, SQLType: "bigint"}}, Rows: rows})
	if err != nil {
		return nil, fmt.Errorf("compile ledger-pair dictionary: %w", err)
	}
	if err := store.PutOrdinalSnapshotPublication(ctx, index.ManifestDigest(), index, nil); err != nil {
		return nil, err
	}
	set, err := ordinal.NewDictionarySetManifest(fixtureDigest, ordinal.DictionarySetMember{
		PublicationName: fmt.Sprintf("ledgerpair-%d", facts), DictionaryDigest: index.DictionaryDigest(),
		ManifestDigest: index.ManifestDigest()})
	if err != nil {
		return nil, err
	}
	if err := store.PutOrdinalDictionarySet(ctx, set); err != nil {
		return nil, err
	}
	setDigest, err := control.OrdinalDictionarySetDigest(set)
	if err != nil {
		return nil, err
	}
	// The V4/V5 cutover is one-way per Control database and refused once
	// queries exist, so it runs only on the first fixture of a database.
	var activated bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM v4_cutover_state)`).Scan(&activated); err != nil {
		return nil, err
	}
	if !activated {
		if err := store.EnforceExposureDeploymentMode(ctx, fixtureDigest, true); err != nil {
			return nil, err
		}
	}
	result := &fixture{facts: facts, index: index, setDigest: setDigest,
		rows: make([]ordinal.FactRef, total), cells: make([]ordinal.FactRef, total),
		rowHex: make([]string, total), cellHex: make([]string, total)}
	for row := int64(0); row < total; row++ {
		refs, ok := index.LookupEntity(entityKey(row))
		if !ok {
			return nil, fmt.Errorf("compiled dictionary lacks row %d", row)
		}
		cell, ok := refs.Cells[fixtureField]
		if !ok {
			return nil, fmt.Errorf("compiled dictionary lacks the %s cell of row %d", fixtureField, row)
		}
		result.rows[row], result.cells[row] = refs.Row, cell
		rowHash, err := index.Hash(refs.Row)
		if err != nil {
			return nil, err
		}
		cellHash, err := index.Hash(cell)
		if err != nil {
			return nil, err
		}
		result.rowHex[row], result.cellHex[row] = hex.EncodeToString(rowHash[:]), hex.EncodeToString(cellHash[:])
	}
	fixtures[key] = result
	return result, nil
}

func compositeFact(contextDigest, name string, rows int64) (control.OrdinalDynamicFact, error) {
	setDigest, err := exposure.PredicateSetHashV1(nil)
	if err != nil {
		return control.OrdinalDynamicFact{}, err
	}
	plan := sha256.Sum256([]byte("ledgerpair-plan:" + name))
	result := sha256.Sum256([]byte("ledgerpair-result:" + name))
	fact, err := exposure.NewCompositeOutcomeFactV5(exposure.CompositeOutcomeFactV5{
		QueryNormalFormVersion: "taskgate-query-normal-form-v4", QueryNormalFormSHA256: hex.EncodeToString(plan[:]),
		ResultObservationSHA256: hex.EncodeToString(result[:]), VisibleRows: rows,
		PredicateContextSHA256: contextDigest, PredicateSetSHA256: setDigest, PredicateAtomCount: 0})
	if err != nil {
		return control.OrdinalDynamicFact{}, err
	}
	hash, err := fact.Hash()
	if err != nil {
		return control.OrdinalDynamicFact{}, err
	}
	payload, err := fact.CanonicalPayload()
	if err != nil {
		return control.OrdinalDynamicFact{}, err
	}
	return control.OrdinalDynamicFact{SHA256: hash, Kind: control.OrdinalDynamicCompositeOutcome, CanonicalPayload: payload}, nil
}

type operation struct {
	name            string
	rows, cells     []ordinal.FactRef
	rowHex, cellHex []string
	composite       control.OrdinalDynamicFact
	compositeHex    string
	visible         int64
}

func (f *fixture) operation(contextDigest, name string, from, to int64) (operation, error) {
	op := operation{name: name, rows: f.rows[from:to], cells: f.cells[from:to],
		rowHex: f.rowHex[from:to], cellHex: f.cellHex[from:to], visible: to - from}
	composite, err := compositeFact(contextDigest, name, op.visible)
	if err != nil {
		return op, err
	}
	op.composite, op.compositeHex = composite, composite.SHA256
	return op, nil
}

func (f *fixture) observation(op operation) (control.OrdinalExposureObservation, error) {
	release, err := ordinal.NewBitmapSet(op.cells...)
	if err != nil {
		return control.OrdinalExposureObservation{}, err
	}
	influence, err := ordinal.NewBitmapSet(op.rows...)
	if err != nil {
		return control.OrdinalExposureObservation{}, err
	}
	empty, err := ordinal.NewBitmapSet()
	if err != nil {
		return control.OrdinalExposureObservation{}, err
	}
	return control.OrdinalExposureObservation{ProfileVersion: exposure.ProfileV5, DictionarySetDigest: f.setDigest,
		Release: control.OrdinalHybridSet{Static: release}, Influence: control.OrdinalHybridSet{Static: influence},
		Outcome: control.OrdinalHybridSet{Static: empty, DynamicFacts: []control.OrdinalDynamicFact{op.composite}}}, nil
}

func provisionRoot(ctx context.Context, store *control.Store, rootID string, limits control.ExposureLimits) error {
	expires := time.Now().UTC().Add(2 * time.Hour)
	principalID := "principal_" + rootID
	if err := store.CreatePrincipal(ctx, control.Principal{ID: principalID, Subject: "alice_" + rootID, Role: "requester"}); err != nil {
		return err
	}
	if err := store.CreateTask(ctx, control.Task{ID: rootID, PrincipalID: principalID, Objective: "ledger pair",
		State: control.TaskAwaitingApproval, CatalogVersion: "catalog-ledgerpair",
		RequestContext: []byte(`{}`), ExpiresAt: &expires}); err != nil {
		return err
	}
	predicate := &control.PredicateFootprintLimitsV1{Version: exposure.PredicateFootprintVersion,
		MaxRawLiteralsPerQuery: 20000, MaxUniqueAtomsPerQuery: 10000,
		MaxAtomPayloadBytes: 4096, MaxTotalAtomPayloadBytes: 8 << 20}
	callback := control.ApprovalCallback{EventID: "oa_" + rootID, RawPayload: []byte(`{"decision":"approved"}`),
		ExpectedState: control.TaskAwaitingApproval, NewState: control.TaskActive, Response: []byte(`{"ok":true}`),
		Event: control.ApprovalEvent{TaskID: rootID, Actor: "bob", Decision: "approved", Payload: []byte(`{"route":"manual"}`)},
		Grant: &control.TaskGrant{TaskID: rootID, Subject: "alice_" + rootID, Purpose: "ledger pair",
			ApprovedProducts: []string{"ledgerpair"}, ApprovedColumns: map[string][]string{"ledgerpair": {fixtureField}},
			MandatoryScope: []byte(`{}`), SensitivityCeiling: "internal",
			Budget:    control.BudgetLimits{Queries: 10, Rows: 1 << 40, DBMS: 1 << 40},
			Exposure:  control.ExposureGrant{Limits: limits, ProfileVersion: exposure.ProfileV5, PredicateFootprint: predicate},
			ExpiresAt: expires, CatalogVersion: "catalog-ledgerpair", CatalogDigest: fixtureDigest,
			DatasourceID: fixtureDatasource, SchemaDigest: fixtureDigest, ApprovalReceipt: "receipt_" + rootID}}
	_, err := store.ApplyApprovalCallback(ctx, callback)
	return err
}

// settle reserves and settles one operation through the Gateway's Control
// entry point. It returns the wall time and the fact-store phase.
func (f *fixture) settle(ctx context.Context, store *control.Store, rootID, queryID string, op operation) (time.Duration, time.Duration, error) {
	if _, err := store.ReserveBudget(ctx, control.ReserveRequest{QueryID: queryID, TaskID: rootID,
		RequestID: "request-" + queryID, Actor: "alice", RequestDigest: "digest-" + queryID,
		SQLFingerprint: "fingerprint-" + queryID, CatalogVersion: "catalog-ledgerpair", CatalogDigest: fixtureDigest,
		DatasourceID: fixtureDatasource, SchemaDigest: fixtureDigest, ManifestDigest: fixtureDigest,
		GrantDigest: fixtureDigest, PolicyDecision: "ALLOW", RequestedRows: op.visible, RequestedDBMS: 10,
		Exposure: &control.ExposureReservationRequest{ProfileVersion: exposure.ProfileV5,
			EstimatedReleaseFacts: op.visible, EstimatedInfluenceFacts: op.visible, EstimatedOutcomeFacts: 1}}); err != nil {
		return 0, 0, fmt.Errorf("reserve %s: %w", queryID, err)
	}
	observation, err := f.observation(op)
	if err != nil {
		return 0, 0, err
	}
	started := time.Now()
	_, _, metrics, err := store.FinalizeOrdinalQueryMeasuredWithReceipt(ctx, control.BudgetSettlement{QueryID: queryID,
		Rows: op.visible, DBMS: 1, OrdinalExposure: &observation}, []byte(`{"ok":true}`), nil, nil)
	return time.Since(started), metrics.ExposureFactStore, err
}

func digestOf(values []string) string {
	ordered := append([]string(nil), values...)
	sort.Strings(ordered)
	hash := sha256.New()
	_, _ = hash.Write([]byte("TASKGATE-LEDGERPAIR-SET-V1\x00"))
	for _, value := range ordered {
		_, _ = hash.Write([]byte(value))
	}
	return hex.EncodeToString(hash.Sum(nil))
}

// bitmapDigest is the head digest of a static-only set, recomputed here from
// its documented definition (control ordinalHybridSetDigest: domain, the
// dictionary-set digest and the static bitmap digest as length-prefixed
// parts, then the dynamic-fact count, zero here).
func bitmapDigest(dictionarySet string, refs []ordinal.FactRef) (string, error) {
	set, err := ordinal.NewBitmapSet(refs...)
	if err != nil {
		return "", err
	}
	static, err := set.Digest()
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	hash.Write([]byte("TASKGATE-V4-HYBRID-SET-V1\x00"))
	for _, part := range []string{dictionarySet, static} {
		var length [8]byte
		binary.BigEndian.PutUint64(length[:], uint64(len(part)))
		hash.Write(length[:])
		hash.Write([]byte(part))
	}
	var count [8]byte
	hash.Write(count[:])
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func ms(value time.Duration) float64 { return float64(value.Microseconds()) / 1000 }

// RunBitmapPair settles a history of N rows (Release = their amount cells,
// Dependency = their row facts), a candidate of N rows overlapping the history
// by overlap percent (the exposure limit is exactly history + candidate
// novelty, so it is admitted) and one fresh probe row (refused: the limit is
// exhausted) through both ledgers in one Control PostgreSQL. rootID must be
// fresh for the database.
func RunBitmapPair(ctx context.Context, store *control.Store, db *sql.DB, dsn string, facts int64, overlap int,
	rootID string) (BitmapPair, error) {
	if facts < 2 || (overlap != 0 && overlap != 100) {
		return BitmapPair{}, errors.New("ledger pair supports N >= 2 at 0 or 100 percent overlap")
	}
	f, err := loadFixture(ctx, store, db, dsn, facts)
	if err != nil {
		return BitmapPair{}, err
	}
	// 0 percent: the candidate is rows [N,2N); 100 percent: the history again.
	candidateStart, probeRow := facts, 2*facts
	if overlap == 100 {
		candidateStart = 0
	}
	novel := facts * int64(100-overlap) / 100
	limit := facts + novel
	pair := BitmapPair{Facts: facts, OverlapPercent: overlap, Limit: limit}
	contextDigest := sha256.Sum256([]byte("ledgerpair-context:" + rootID))
	history, err := f.operation(hex.EncodeToString(contextDigest[:]), rootID+"/history", 0, facts)
	if err != nil {
		return pair, err
	}
	candidate, err := f.operation(hex.EncodeToString(contextDigest[:]), rootID+"/candidate", candidateStart, candidateStart+facts)
	if err != nil {
		return pair, err
	}
	probe, err := f.operation(hex.EncodeToString(contextDigest[:]), rootID+"/probe", probeRow, probeRow+1)
	if err != nil {
		return pair, err
	}

	// Production.
	limits := control.ExposureLimits{ReleaseFacts: limit, InfluenceFacts: limit, OutcomeFacts: outcomeLimit}
	if err := provisionRoot(ctx, store, rootID, limits); err != nil {
		return pair, fmt.Errorf("provision root: %w", err)
	}
	if _, _, err := f.settle(ctx, store, rootID, rootID+"-q1", history); err != nil {
		return pair, fmt.Errorf("production history: %w", err)
	}
	head, err := store.GetExposureLedger(ctx, rootID)
	if err != nil {
		return pair, err
	}
	pair.Production.HistoryNovelRelease, pair.Production.HistoryNovelInfluence = head.Used.ReleaseFacts, head.Used.InfluenceFacts
	wall, factStore, err := f.settle(ctx, store, rootID, rootID+"-q2", candidate)
	switch {
	case err == nil:
		pair.Production.CandidateAdmit = true
	case errors.Is(err, control.ErrExposureBudgetExhausted):
	default:
		return pair, fmt.Errorf("production candidate: %w", err)
	}
	pair.Production.CandidateSettleMS, pair.Production.FactStoreMS = ms(wall), ms(factStore)
	after, err := store.GetExposureLedger(ctx, rootID)
	if err != nil {
		return pair, err
	}
	pair.Production.CandidateNovelRelease = after.Used.ReleaseFacts - head.Used.ReleaseFacts
	pair.Production.CandidateNovelInfl = after.Used.InfluenceFacts - head.Used.InfluenceFacts
	_, _, err = f.settle(ctx, store, rootID, rootID+"-q3", probe)
	switch {
	case err == nil:
		pair.Production.ProbeAdmit = true
	case errors.Is(err, control.ErrExposureBudgetExhausted):
	default:
		return pair, fmt.Errorf("production probe: %w", err)
	}
	final, err := store.GetExposureLedger(ctx, rootID)
	if err != nil {
		return pair, err
	}
	pair.Production.UsedRelease, pair.Production.UsedInfluence = final.Used.ReleaseFacts, final.Used.InfluenceFacts
	// The bitmap ledger stores content-addressed sets shared across roots;
	// its size is the bitmap store after this sample.
	if err := db.QueryRowContext(ctx, `SELECT
	    (SELECT count(*) FROM v4_bitmap_containers) + (SELECT count(*) FROM v4_bitmap_sets),
	    pg_total_relation_size('v4_bitmap_containers') + pg_total_relation_size('v4_bitmap_sets') +
	    pg_total_relation_size('v4_bitmap_set_containers')`).Scan(&pair.Production.StoredRows, &pair.Production.StoredBytes); err != nil {
		return pair, err
	}
	union := func(from, to []string) []string { return append(append([]string(nil), from...), to...) }
	releaseUnion := f.cellHex[0:facts]
	influenceUnion := f.rowHex[0:facts]
	if overlap == 0 {
		releaseUnion = union(f.cellHex[0:facts], f.cellHex[facts:2*facts])
		influenceUnion = union(f.rowHex[0:facts], f.rowHex[facts:2*facts])
	}
	// The production head's stored set digests must equal the digests of the
	// model unions built from the same dictionary refs.
	var headRelease, headInfluence string
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(release_set_sha256,''),COALESCE(influence_set_sha256,'')
	    FROM v5_exposure_root_heads WHERE root_task_id=$1`, rootID).Scan(&headRelease, &headInfluence); err != nil {
		return pair, err
	}
	modelRelease, modelInfluence := f.cells[0:facts], f.rows[0:facts]
	if overlap == 0 {
		modelRelease, modelInfluence = f.cells[0:2*facts], f.rows[0:2*facts]
	}
	releaseDigest, err := bitmapDigest(f.setDigest, modelRelease)
	if err != nil {
		return pair, err
	}
	influenceDigest, err := bitmapDigest(f.setDigest, modelInfluence)
	if err != nil {
		return pair, err
	}
	if headRelease == releaseDigest && headInfluence == influenceDigest {
		pair.Production.ReleaseUnionSHA, pair.Production.InfluenceUnionSH = digestOf(releaseUnion), digestOf(influenceUnion)
	} else {
		pair.Production.ReleaseUnionSHA, pair.Production.InfluenceUnionSH = "head:"+headRelease, "head:"+headInfluence
	}

	// Naive.
	ledger, err := naiveledger.Open(ctx, db)
	if err != nil {
		return pair, err
	}
	naiveRoot := "naive-" + rootID
	if err := ledger.CreateRoot(ctx, naiveRoot, naiveledger.Limits{Release: limit, Influence: limit, Outcome: outcomeLimit}); err != nil {
		return pair, err
	}
	obs := func(op operation) naiveledger.Observation {
		return naiveledger.Observation{QueryID: op.name, Release: op.cellHex, Influence: op.rowHex, Outcome: []string{op.compositeHex}}
	}
	charge, _, err := ledger.Settle(ctx, naiveRoot, obs(history))
	if err != nil {
		return pair, fmt.Errorf("naive history: %w", err)
	}
	pair.Naive.HistoryNovelRelease, pair.Naive.HistoryNovelInfluence = charge.Release, charge.Influence
	charge, metrics, err := ledger.Settle(ctx, naiveRoot, obs(candidate))
	switch {
	case err == nil:
		pair.Naive.CandidateAdmit = true
		pair.Naive.CandidateNovelRelease, pair.Naive.CandidateNovelInfl = charge.Release, charge.Influence
	case errors.Is(err, naiveledger.ErrBudgetExhausted):
	default:
		return pair, fmt.Errorf("naive candidate: %w", err)
	}
	pair.Naive.CandidateSettleMS, pair.Naive.FactStoreMS = ms(metrics.Total), ms(metrics.Insert)
	if _, _, err = ledger.Settle(ctx, naiveRoot, obs(probe)); err == nil {
		pair.Naive.ProbeAdmit = true
	} else if !errors.Is(err, naiveledger.ErrBudgetExhausted) {
		return pair, fmt.Errorf("naive probe: %w", err)
	}
	read := func(dimension string) ([]string, error) {
		rows, err := db.QueryContext(ctx, `SELECT encode(fact_sha256,'hex') FROM b5_naive_facts WHERE root_id=$1 AND dimension=$2`,
			naiveRoot, dimension)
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
	releaseSet, err := read(naiveledger.Release)
	if err != nil {
		return pair, err
	}
	influenceSet, err := read(naiveledger.Influence)
	if err != nil {
		return pair, err
	}
	pair.Naive.UsedRelease, pair.Naive.UsedInfluence = int64(len(releaseSet)), int64(len(influenceSet))
	pair.Naive.ReleaseUnionSHA, pair.Naive.InfluenceUnionSH = digestOf(releaseSet), digestOf(influenceSet)
	if err := db.QueryRowContext(ctx, `SELECT count(*), COALESCE(sum(pg_column_size(f.*)),0) FROM b5_naive_facts f WHERE root_id=$1`,
		naiveRoot).Scan(&pair.Naive.StoredRows, &pair.Naive.StoredBytes); err != nil {
		return pair, err
	}
	return pair, nil
}

// Check is the pass criterion of one pair: both ledgers reproduce the
// fixture's novelty and decisions and settle the same unions.
func (pair BitmapPair) Check() error {
	novel := pair.Facts * int64(100-pair.OverlapPercent) / 100
	for name, arm := range map[string]BitmapArm{"production": pair.Production, "naive": pair.Naive} {
		if arm.HistoryNovelRelease != pair.Facts || arm.HistoryNovelInfluence != pair.Facts ||
			arm.CandidateNovelRelease != novel || arm.CandidateNovelInfl != novel || !arm.CandidateAdmit || arm.ProbeAdmit ||
			arm.UsedRelease != pair.Facts+novel || arm.UsedInfluence != pair.Facts+novel ||
			!(arm.CandidateSettleMS > 0) || arm.StoredRows < 1 || arm.StoredBytes < 1 ||
			len(arm.ReleaseUnionSHA) != 64 || len(arm.InfluenceUnionSH) != 64 {
			return fmt.Errorf("%s bitmap-ledger arm disagrees with the fixture: %+v", name, arm)
		}
	}
	if pair.Production.ReleaseUnionSHA != pair.Naive.ReleaseUnionSHA ||
		pair.Production.InfluenceUnionSH != pair.Naive.InfluenceUnionSH {
		return errors.New("the two ledgers settled different unions")
	}
	return nil
}
