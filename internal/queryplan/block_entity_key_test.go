package queryplan

import (
	"errors"
	"strings"
	"testing"
)

// A product whose entity key names a block of rows gets a companion with one
// row per (group, block): grouped by the keys, every other evidence field
// carried through MIN so the dependency program still finds its column.
func TestCompileOrdinalBlockProductAggregatesTheCompanion(t *testing.T) {
	product := ordinalTestProduct()
	product.BlockEntityKey = true
	plan := QueryPlan{
		Product: "expenses", Columns: []string{"department"},
		Aggregates: []Aggregate{{Function: "sum", Column: "amount", Alias: "total"}},
		Filters:    []Filter{{Column: "scope", Op: "=", Value: "Sales"}},
		GroupBy:    []string{"department"},
	}
	perRow, err := CompileOrdinal(plan, ordinalTestProduct())
	if err != nil {
		t.Fatal(err)
	}
	perBlock, err := CompileOrdinal(plan, product)
	if err != nil {
		t.Fatal(err)
	}
	// What the agent asked for does not change with how it is accounted.
	if perBlock.VisibleSQL != perRow.VisibleSQL {
		t.Fatalf("visible SQL differs:\n%s\n%s", perBlock.VisibleSQL, perRow.VisibleSQL)
	}
	companion := perBlock.ProvenanceSQL
	for _, want := range []string{
		`GROUP BY "department", "id"`, `min("amount") AS "amount"`, `min("scope") AS "scope"`,
		`ORDER BY "department" ASC, "id" ASC`, `"scope" = E'Sales'`,
	} {
		if !strings.Contains(companion, want) {
			t.Fatalf("block companion lacks %s:\n%s", want, companion)
		}
	}
	if strings.Contains(perRow.ProvenanceSQL, "GROUP BY") {
		t.Fatalf("a per-row companion must stay one row per contributing row:\n%s", perRow.ProvenanceSQL)
	}
	// The program reads the same fields either way.
	if strings.Join(perBlock.ProvenanceFields, ",") != strings.Join(perRow.ProvenanceFields, ",") {
		t.Fatalf("provenance fields %v, want %v", perBlock.ProvenanceFields, perRow.ProvenanceFields)
	}
	// And the dependency program is the same program: only how many rows feed it differs.
	perRowDigest, _ := perRow.OrdinalProgram.Digest()
	perBlockDigest, _ := perBlock.OrdinalProgram.Digest()
	if perRowDigest == "" || perRowDigest != perBlockDigest {
		t.Fatalf("dependency programs differ: %s vs %s", perRowDigest, perBlockDigest)
	}
}

// MIN in the companion is the Gateway's bookkeeping, so it must not depend on
// the aggregates the product lets agents use, nor widen them.
func TestCompileOrdinalBlockCompanionDoesNotNeedMinAllowed(t *testing.T) {
	product := ordinalTestProduct()
	product.BlockEntityKey = true
	if _, allowed := product.AllowedAggregates["min"]; allowed {
		t.Fatal("fixture is expected not to allow MIN")
	}
	plan := QueryPlan{
		Product: "expenses", Columns: []string{"department"}, GroupBy: []string{"department"},
		Aggregates: []Aggregate{{Function: "count", Column: "*", Alias: "requests"}},
	}
	if _, err := CompileOrdinal(plan, product); err != nil {
		t.Fatal(err)
	}
	if _, allowed := product.AllowedAggregates["min"]; allowed {
		t.Fatal("compiling widened the product's allowed aggregates")
	}
	plan.Aggregates = []Aggregate{{Function: "min", Column: "amount", Alias: "smallest"}}
	if _, err := CompileOrdinal(plan, product); err == nil {
		t.Fatal("an agent's MIN was admitted on a product that does not allow it")
	}
}

// A row of such a product has no published identity, so a plan that returns
// rows cannot be accounted and is refused by name.
func TestCompileOrdinalBlockProductRefusesRows(t *testing.T) {
	product := ordinalTestProduct()
	product.BlockEntityKey = true
	plan := QueryPlan{Product: "expenses", Columns: []string{"department", "amount"}}
	if _, err := CompileOrdinal(plan, product); !errors.Is(err, ErrBlockProductNeedsGrouping) {
		t.Fatalf("CompileOrdinal error = %v, want ErrBlockProductNeedsGrouping", err)
	}
	if _, err := CompileOrdinal(plan, ordinalTestProduct()); err != nil {
		t.Fatalf("the same plan on a per-row product must compile: %v", err)
	}
}

func TestCompileRelationalRefusesBlockProducts(t *testing.T) {
	left, right := ordinalTestProduct(), ordinalTestProduct()
	right.Name, right.StableRole = "other", "other"
	right.BlockEntityKey = true
	plan := QueryPlan{From: &From{}, Columns: []string{"department"}}
	_, err := CompileRelational(plan, map[string]Product{"expenses": left, "other": right})
	if err == nil || !strings.Contains(err.Error(), "accounted per block") {
		t.Fatalf("CompileRelational error = %v, want the block refusal", err)
	}
}
