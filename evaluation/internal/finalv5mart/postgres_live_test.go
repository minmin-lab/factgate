package finalv5mart

import (
	"context"
	"errors"
	"net/url"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"taskbound.local/agent-data-gateway/internal/testpostgres"
)

// TestPublishLive runs both refusals and a clean publication on PostgreSQL.
func TestPublishLive(t *testing.T) {
	dsn := testpostgres.SchemaDSN(t)
	parsed, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := parsed.Query().Get("search_path")
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	db := Postgres{Pool: pool}
	spec := DefaultSpec(false)
	spec.SourceRelation, spec.FrozenRelation, spec.BlockRelation = schema+".src", schema+".frozen", schema+".blocks"
	spec.Owner, spec.Reader = "", ""
	setup := []string{
		`CREATE TABLE ` + spec.SourceRelation + ` (order_month date, region text, channel text, account_type text,
		  segment text, department text, measure_1 bigint, measure_2 numeric(18,2), measure_3 bigint)`,
		`INSERT INTO ` + spec.SourceRelation + ` VALUES
		  ('2025-01-01','R01','C01','A1','S0001','dept_a',1,1.50,1),
		  ('2025-01-01','R01','C01','A1','S0002','dept_a',2,2.50,2),
		  ('2025-01-01','R01',NULL,'A1','S0003','dept_a',4,4.00,4),
		  ('2025-01-01','R02','C01','A2','S0001','dept_a',8,8.00,8)`,
	}
	if err := db.Exec(ctx, setup); err != nil {
		t.Fatal(err)
	}
	// A NULL text key is fine: it is published under the placeholder.
	if err := RunChecks(ctx, db, spec, GrainBlock); err != nil {
		t.Fatalf("clean data refused: %v", err)
	}
	// (a) the placeholder appears as a real value.
	if err := db.Exec(ctx, []string{`INSERT INTO ` + spec.SourceRelation +
		` VALUES ('2025-01-01','R03','(blank)','A1','S0001','dept_a',1,1,1)`}); err != nil {
		t.Fatal(err)
	}
	var refused *RefusalError
	if err := Publish(ctx, db, spec, GrainBlock); !errors.As(err, &refused) || refused.Check != "placeholder_collision" ||
		refused.Column != "channel" || refused.Rows != 1 {
		t.Fatalf("placeholder collision not refused: %v", err)
	}
	if err := db.Exec(ctx, []string{`DELETE FROM ` + spec.SourceRelation + ` WHERE channel = '(blank)'`,
		`INSERT INTO ` + spec.SourceRelation + ` VALUES (NULL,'R03','C02','A1','S0001','dept_a',1,1,1)`}); err != nil {
		t.Fatal(err)
	}
	// (b) a NULL in the non-text key column.
	if err := Publish(ctx, db, spec, GrainBlock); !errors.As(err, &refused) || refused.Check != "null_non_text_key" ||
		refused.Column != "order_month" {
		t.Fatalf("NULL non-text key not refused: %v", err)
	}
	if err := db.Exec(ctx, []string{`DELETE FROM ` + spec.SourceRelation + ` WHERE order_month IS NULL`}); err != nil {
		t.Fatal(err)
	}
	if err := Publish(ctx, db, spec, GrainBlock); err != nil {
		t.Fatalf("clean publication failed: %v", err)
	}
	var blocks, blankBlocks, sum int64
	if err := pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE channel = '(blank)'), sum(measure_1) FROM `+
		spec.BlockRelation).Scan(&blocks, &blankBlocks, &sum); err != nil {
		t.Fatal(err)
	}
	if blocks != 3 || blankBlocks != 1 || sum != 15 {
		t.Fatalf("block relation: %d blocks, %d placeholder blocks, sum %d", blocks, blankBlocks, sum)
	}
}
