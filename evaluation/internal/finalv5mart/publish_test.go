package finalv5mart

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// fakeDB answers each check query with the count registered for the first
// substring it contains, and records what would have been executed.
type fakeDB struct {
	counts   map[string]int64
	executed []string
}

func (db *fakeDB) Count(_ context.Context, query string) (int64, error) {
	for fragment, count := range db.counts {
		if strings.Contains(query, fragment) {
			return count, nil
		}
	}
	return 0, nil
}

func (db *fakeDB) Exec(_ context.Context, statements []string) error {
	db.executed = append(db.executed, statements...)
	return nil
}

func TestPublishCleanDataCreatesFrozenCopyAndBlocks(t *testing.T) {
	db := &fakeDB{}
	if err := Publish(context.Background(), db, DefaultSpec(false), GrainBlock); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(db.executed, ";\n")
	for _, want := range []string{
		"CREATE MATERIALIZED VIEW reporting.final_v5_mart_frozen AS",
		"COALESCE(region, '(blank)') AS region",
		"COALESCE(segment, '(blank)') AS segment", // block grain: segment is not a key, see below
		"ORDER BY order_month, region, channel, account_type",
		"CREATE MATERIALIZED VIEW reporting.final_v5_mart_blocks AS",
		"'*'::text AS segment",
		"min(department) AS department",
		"COALESCE(sum(measure_1), 0)::bigint AS measure_1",
		"COALESCE(sum(measure_2), 0)::numeric AS measure_2",
		"GROUP BY order_month, region, channel, account_type",
		"ALTER MATERIALIZED VIEW reporting.final_v5_mart_blocks OWNER TO taskgate_snapshot_owner",
		"GRANT SELECT ON reporting.final_v5_mart_frozen TO gateway_reader",
	} {
		if want == "COALESCE(segment, '(blank)') AS segment" {
			if strings.Contains(joined, want) {
				t.Fatal("block grain COALESCEd a column that is not a block key")
			}
			continue
		}
		if !strings.Contains(joined, want) {
			t.Fatalf("publication SQL lacks %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "COALESCE(order_month") {
		t.Fatal("a non-text key was COALESCEd to the text placeholder")
	}
}

func TestPublishRowGrainHasNoBlockRelation(t *testing.T) {
	db := &fakeDB{}
	if err := Publish(context.Background(), db, DefaultSpec(true), GrainRow); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(db.executed, ";\n")
	if strings.Contains(joined, BlockRelation) || !strings.Contains(joined, "COALESCE(segment, '(blank)') AS segment") ||
		!strings.Contains(joined, "measure_30") {
		t.Fatalf("row-grain publication SQL is wrong:\n%s", joined)
	}
}

func TestPublishRefusesPlaceholderCollision(t *testing.T) {
	db := &fakeDB{counts: map[string]int64{"WHERE channel = '(blank)'": 7}}
	err := Publish(context.Background(), db, DefaultSpec(false), GrainBlock)
	var refused *RefusalError
	if !errors.As(err, &refused) || refused.Check != "placeholder_collision" || refused.Column != "channel" || refused.Rows != 7 {
		t.Fatalf("collision not refused: %v", err)
	}
	if !strings.Contains(err.Error(), `publication refused: the NULL placeholder "(blank)" occurs as a real value in key column channel (7 rows)`) {
		t.Fatalf("refusal message unclear: %v", err)
	}
	if len(db.executed) != 0 {
		t.Fatal("a refused publication still executed statements")
	}
}

func TestPublishRefusesNullNonTextKey(t *testing.T) {
	db := &fakeDB{counts: map[string]int64{"WHERE order_month IS NULL": 3}}
	for _, grain := range []Grain{GrainBlock, GrainRow} {
		err := Publish(context.Background(), db, DefaultSpec(false), grain)
		var refused *RefusalError
		if !errors.As(err, &refused) || refused.Check != "null_non_text_key" || refused.Column != "order_month" {
			t.Fatalf("%s: NULL non-text key not refused: %v", grain, err)
		}
		if !strings.Contains(err.Error(), "non-text key column order_month has 3 NULL values") {
			t.Fatalf("refusal message unclear: %v", err)
		}
	}
	if len(db.executed) != 0 {
		t.Fatal("a refused publication still executed statements")
	}
}

func TestChecksCoverExactlyTheKeyInUse(t *testing.T) {
	spec := DefaultSpec(false)
	block, err := spec.Checks(GrainBlock)
	if err != nil {
		t.Fatal(err)
	}
	row, err := spec.Checks(GrainRow)
	if err != nil {
		t.Fatal(err)
	}
	if len(block) != 4 || len(row) != 5 || block[0].Name != "null_non_text_key" || block[1].Name != "placeholder_collision" ||
		row[4].Column != "segment" {
		t.Fatalf("unexpected checks: block=%+v row=%+v", block, row)
	}
}

func TestSpecRejectsUnsafeNames(t *testing.T) {
	spec := DefaultSpec(false)
	spec.SourceRelation = "mart.rows; DROP TABLE x"
	if _, err := spec.Statements(GrainRow); err == nil {
		t.Fatal("unsafe relation accepted")
	}
	spec = DefaultSpec(false)
	spec.BlockKey = []string{"order_month", "no_such_column"}
	if err := spec.Validate(GrainBlock); err == nil {
		t.Fatal("unknown key column accepted")
	}
	spec = DefaultSpec(false)
	spec.Placeholder = "it's"
	statements, err := spec.Statements(GrainRow)
	if err != nil || !strings.Contains(strings.Join(statements, "\n"), "'it''s'") {
		t.Fatalf("placeholder not quoted: %v", err)
	}
}

func TestSnapshotInputShape(t *testing.T) {
	arm := Arm{Months: 4, Grain: GrainBlock}
	input, err := SnapshotInput(DefaultSpec(false), arm, "mart_src", "taskgate-final-v5-mart", strings.Repeat("0", 64))
	if err != nil {
		t.Fatal(err)
	}
	if input.SourceRelation != BlockRelation || len(input.EntityKeyFields) != 4 || len(input.Snapshot.Fields) != 18 ||
		input.PublicationName != "final-v5-mart-block-m4-narrow-v1" ||
		input.OrdinalSidecar != "taskgate_ordinal.final_v5_mart_block_m4_narrow_v1" {
		t.Fatalf("unexpected input: %+v", input)
	}
	if input.Snapshot.Fields[3].CanonicalFieldID != "final_v5_mart.region" || input.Snapshot.Fields[2].Collation != "en_US.utf8" {
		t.Fatalf("field doubling wrong: %+v", input.Snapshot.Fields[:4])
	}
	wide, err := SnapshotInput(DefaultSpec(true), Arm{Months: 1, Grain: GrainRow, Wide: true}, "mart_src", "taskgate-final-v5-mart", strings.Repeat("0", 64))
	if err != nil || len(wide.Snapshot.Fields) != 72 || wide.SourceRelation != FrozenRelation || len(wide.EntityKeyFields) != 5 {
		t.Fatalf("wide row input wrong: %v %d", err, len(wide.Snapshot.Fields))
	}
}
