package gateway

import (
	"context"
	"strings"
	"testing"

	"taskbound.local/agent-data-gateway/internal/queryplan"
)

// A row whose block key the publication does not hold (a NULL key) is part of
// the visible aggregate but has no snapshot row. The derivation cannot see a
// row the companion leaves out, so the per-block companion keeps it (left
// join) and the derivation refuses the NULL handle it arrives with.
func TestBlockCompanionRowWithoutSnapshotRowFailsClosed(t *testing.T) {
	product := compactOrdinalProduct()
	product.BlockEntityKey = true
	compiled, err := queryplan.CompileOrdinal(queryplan.QueryPlan{
		Product: product.Name, Columns: []string{"department"}, GroupBy: []string{"department"},
		Aggregates: []queryplan.Aggregate{{Function: "sum", Column: "amount", Alias: "total"}},
	}, product)
	if err != nil {
		t.Fatal(err)
	}
	// Two published blocks of Sales; the reporting view also holds a Sales
	// row with a NULL block key worth 5, so the visible total is 35.
	rows := []map[string]any{
		{"id": int64(1), "department": "Sales", "amount": int64(10)},
		{"id": int64(2), "department": "Sales", "amount": int64(20)},
	}
	fixture := newOrdinalDerivationFixture(t, compiled.OrdinalProgram, rows)
	visible := ordinalVisibleResult(fixture.program, []map[string]any{
		groupedVisibleValues(fixture.program, "Sales", int64(35)),
	})

	// What an inner-joined companion delivers: the NULL-key row is simply
	// absent, and nothing in the derivation can tell -- it settles the two
	// published blocks only. This is why the check has to live in the
	// companion statement rather than here.
	fixture.derive(t, visible, []ordinalProvenanceInput{{row: 0, branch: -1}, {row: 1, branch: -1}})

	// What the left-joined companion delivers: the same two rows, then the
	// NULL-key group (NULL sorts last) with no handle and no key.
	deriver := fixture.newDeriver(t, visible, fixture.indexes())
	var failure error
	for _, input := range []ordinalProvenanceInput{{row: 0, branch: -1}, {row: 1, branch: -1}} {
		if failure = deriver.Row(context.Background(), fixture.provenanceValues(t, input)); failure != nil {
			t.Fatalf("published row refused: %v", failure)
		}
	}
	unmatched := fixture.provenanceValues(t, ordinalProvenanceInput{row: 0, branch: -1})
	for _, source := range fixture.program.Sources {
		unmatched[fixture.positions[source.HandleAlias]] = nil
		for _, key := range source.EntityKey {
			unmatched[fixture.positions[key.ProvenanceAlias]] = nil
		}
	}
	if failure = deriver.Row(context.Background(), unmatched); failure == nil {
		_, failure = deriver.Finish()
	}
	if failure == nil || !strings.Contains(failure.Error(), "matches no snapshot row") {
		t.Fatalf("derivation error = %v, want the unmatched companion row refused", failure)
	}
}
