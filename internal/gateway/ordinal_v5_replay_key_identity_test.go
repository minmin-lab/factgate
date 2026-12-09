package gateway

import (
	"encoding/json"
	"strings"
	"testing"

	"taskbound.local/agent-data-gateway/internal/queryplan"
)

// TestV5SemanticReplayKeySeparatesPages pins the property the normal form owes
// the V5 semantic replay cache: for a single-product V5 query the replay key is
// built from the plan digest (NormalizeV4, physicalquery/prepare.go), the
// predicate footprint, and task/grant/catalog bindings only; no SQL text and no
// separate pagination field enter it. Two pages of one query therefore get
// different replay keys only because OFFSET/LIMIT are part of the normal form.
// If they were not, the second page would replay the first page's stored
// result and observation at zero charge.
func TestV5SemanticReplayKeySeparatesPages(t *testing.T) {
	product := compactOrdinalProduct()
	page := func(offset, limit int) queryplan.QueryPlan {
		return queryplan.QueryPlan{Product: product.Name, Columns: []string{"department", "amount"},
			Filters: []queryplan.Filter{{Column: "amount", Op: ">", Value: json.Number("5")}},
			OrderBy: []queryplan.Order{{Column: "amount", Direction: "asc"}}, Limit: limit, Offset: offset}
	}
	key := func(plan queryplan.QueryPlan) string {
		t.Helper()
		normal, err := queryplan.NormalizeV4(plan, product)
		if err != nil {
			t.Fatal(err)
		}
		planDigest, err := normal.Digest()
		if err != nil {
			t.Fatal(err)
		}
		footprint, err := queryplan.BuildPredicateFootprint(plan, queryplan.PredicateBindings{
			CatalogSHA256: strings.Repeat("a", 64), Products: map[queryplan.PredicateProductKey]queryplan.Product{
				{Role: product.StableRole, Product: product.Name}: product}}, strings.Repeat("e", 64), queryplan.PredicateLimits{})
		if err != nil {
			t.Fatal(err)
		}
		authorization := ordinalSemanticAuthorizationDigestV5(planDigest, strings.Repeat("1", 64), &footprint)
		binding := ordinalSemanticReplayBindingV5("task_pages", strings.Repeat("2", 64), authorization, planDigest,
			strings.Repeat("3", 64), strings.Repeat("4", 64), strings.Repeat("5", 64), &footprint)
		digest, err := binding.Digest()
		if err != nil {
			t.Fatal(err)
		}
		return digest
	}
	first, second, wider := key(page(0, 2)), key(page(2, 2)), key(page(0, 4))
	if first == second {
		t.Fatal("pages 1 and 2 of one query share a V5 semantic replay key")
	}
	if first == wider {
		t.Fatal("LIMIT 2 and LIMIT 4 share a V5 semantic replay key")
	}
	if key(page(2, 2)) != second {
		t.Fatal("the V5 semantic replay key is not deterministic")
	}
}
