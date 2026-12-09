package ledgerpair

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"taskbound.local/agent-data-gateway/internal/control"
)

// TestBitmapPairLive pairs the production V5 bitmap ledger with the naive
// ledger against a migrated Control database (final-v5-control-init), DSN in
// TASKGATE_LEDGERPAIR_TEST_DSN; sizes in TASKGATE_LEDGERPAIR_TEST_SIZES
// (default 10000).
func TestBitmapPairLive(t *testing.T) {
	dsn := os.Getenv("TASKGATE_LEDGERPAIR_TEST_DSN")
	if dsn == "" {
		t.Skip("TASKGATE_LEDGERPAIR_TEST_DSN is not set")
	}
	ctx := context.Background()
	cipher, err := control.NewAES256GCM(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	store, err := control.Open(ctx, dsn, cipher)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	sizes := []int64{10000}
	if raw := os.Getenv("TASKGATE_LEDGERPAIR_TEST_SIZES"); raw != "" {
		sizes = nil
		for _, field := range splitComma(raw) {
			value, err := strconv.ParseInt(field, 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			sizes = append(sizes, value)
		}
	}
	for _, facts := range sizes {
		for _, overlap := range []int{0, 100} {
			root := fmt.Sprintf("task_ledgerpair_%d_%d_%d", facts, overlap, time.Now().UnixNano())
			pair, err := RunBitmapPair(ctx, store, db, dsn, facts, overlap, root)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("N=%d overlap=%d%%: production %.1f ms (fact store %.1f ms, %d objects, %d bytes); naive %.1f ms (insert %.1f ms, %d rows, %d bytes)",
				facts, overlap, pair.Production.CandidateSettleMS, pair.Production.FactStoreMS, pair.Production.StoredRows,
				pair.Production.StoredBytes, pair.Naive.CandidateSettleMS, pair.Naive.FactStoreMS, pair.Naive.StoredRows, pair.Naive.StoredBytes)
			if err := pair.Check(); err != nil {
				t.Fatalf("N=%d overlap=%d: %v\n%+v", facts, overlap, err, pair)
			}
		}
	}
}

func splitComma(value string) []string {
	var out []string
	start := 0
	for index := 0; index <= len(value); index++ {
		if index == len(value) || value[index] == ',' {
			if index > start {
				out = append(out, value[start:index])
			}
			start = index + 1
		}
	}
	return out
}
