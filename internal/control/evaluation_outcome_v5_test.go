package control

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"sort"
	"testing"

	"taskbound.local/agent-data-gateway/internal/testpostgres"
)

func TestEvaluateOutcomeRadixPostgresV5UsesPersistedProductionPathAndZeroGrowthReplay(t *testing.T) {
	dsn := testpostgres.SchemaDSN(t)
	_ = openTestStore(t, dsn, testCipher(t, 93))
	root := make([]string, 100)
	for index := range root {
		root[index] = outcomeTestHash(index)
	}
	candidate := []string{root[0], outcomeTestHash(1000)}
	wantMembers := append(append([]string(nil), root...), candidate[1])
	result, err := EvaluateOutcomeRadixPostgresV5(context.Background(), dsn,
		OutcomeRadixEvaluationRequest{RootHashes: root, CandidateHashes: candidate})
	if err != nil {
		t.Fatal(err)
	}
	if result.BackendTransactionID == 0 || result.RootCardinality != 100 || result.CandidateCardinality != 2 ||
		result.NovelCardinality != 1 || result.UnionCardinality != 101 || result.RootSetSHA256 == result.UnionSetSHA256 ||
		result.UnionSetSHA256 != result.ReplayUnionSHA256 || result.ChangedObjects <= 0 ||
		result.ReplayChangedObjects != 0 || result.Telemetry.BlocksLoaded <= 0 ||
		result.ObservedUnionMemberSHA256 != ordinaryOutcomeMemberDigestForTest(wantMembers) ||
		result.StorageBefore.Objects <= 0 || result.StorageAfter.Objects < result.StorageBefore.Objects {
		t.Fatalf("unexpected persisted evaluation result: %+v", result)
	}
}

func ordinaryOutcomeMemberDigestForTest(values []string) string {
	values = append([]string(nil), values...)
	sort.Strings(values)
	hash := sha256.New()
	_, _ = hash.Write([]byte("TASKGATE-FINAL-V5-ORDINARY-HASH-SET-ORACLE-V1\x00"))
	for _, value := range values {
		_, _ = hash.Write([]byte(value))
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func TestEvaluateOutcomeRadixPostgresV5RejectsDuplicateOrMissingOperandsBeforeBackend(t *testing.T) {
	hash := outcomeTestHash(1)
	for _, request := range []OutcomeRadixEvaluationRequest{
		{},
		{RootHashes: []string{hash, hash}, CandidateHashes: []string{outcomeTestHash(2)}},
		{RootHashes: []string{hash}, CandidateHashes: []string{hash, hash}},
	} {
		if _, err := EvaluateOutcomeRadixPostgresV5(context.Background(), "not-a-real-dsn", request); err == nil {
			t.Fatalf("invalid operands reached/returned from backend: %+v", request)
		}
	}
}

// An autovacuum pass adds visibility/free-space map pages to the radix tables
// without writing any object. The replay invariant must not read that as
// growth: one naive-ledger pair/1e6 warmup failed with "identical Outcome
// radix replay grew PostgreSQL storage" when autovacuum ran between the two
// readings (2026-12-02). VACUUM here stands in for that autovacuum pass.
func TestOutcomeRadixStorageDataBytesIgnoreVacuumMapForks(t *testing.T) {
	dsn := testpostgres.SchemaDSN(t)
	_ = openTestStore(t, dsn, testCipher(t, 94))
	root := make([]string, 5000)
	for index := range root {
		root[index] = outcomeTestHash(index)
	}
	if _, err := EvaluateOutcomeRadixPostgresV5(context.Background(), dsn,
		OutcomeRadixEvaluationRequest{RootHashes: root, CandidateHashes: []string{root[0], outcomeTestHash(9000)}}); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	before, err := outcomeRadixStorageSnapshot(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`VACUUM v5_outcome_hash_sets, v5_outcome_hash_blocks, v5_outcome_hash_leaves`); err != nil {
		t.Fatal(err)
	}
	after, err := outcomeRadixStorageSnapshot(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	if after.Bytes <= before.Bytes {
		t.Fatalf("VACUUM did not add map pages (%d -> %d); the test no longer shows the race", before.Bytes, after.Bytes)
	}
	if after.Objects != before.Objects || after.DataBytes != before.DataBytes {
		t.Fatalf("VACUUM changed objects or data bytes: %+v -> %+v", before, after)
	}
}
