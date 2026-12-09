package queryplan

import (
	"encoding/json"
	"testing"
)

// Normal-form identity coverage (E4b).
//
// The plan digest is the query identity the V5 Outcome composite
// (QueryNormalFormSHA256) and the V5 semantic replay key (Gateway
// ordinalSemanticReplayBindingV5: PlanDigest and the authorization digest are
// both built from it) are keyed by. Every component of query identity must
// therefore change the digest when it changes, and the listed equivalent
// rewrites must not. Single-product V5 plans are identified by NormalizeV4
// (physicalquery/prepare.go), relational V5 plans by SemanticNormalFormV4.

func identityCoverageProduct() Product {
	return Product{
		Name:              "expense",
		Columns:           map[string]struct{}{"id": {}, "month": {}, "department": {}, "amount": {}, "days": {}},
		AllowedAggregates: map[string]struct{}{"sum": {}, "min": {}, "count": {}},
		ColumnTypes: map[string]string{"id": "bigint", "month": "text", "department": "text",
			"amount": "numeric", "days": "bigint"},
		ColumnCollations:  map[string]string{"month": "C", "department": "C"},
		CollationVersions: map[string]string{"month": "identity-coverage-v1", "department": "identity-coverage-v1"},
		SourceNamespace:   "taskgate.identity.coverage", Snapshot: "identity-coverage-snapshot",
		StableRole: "expense", StableEntityKey: []string{"id"},
	}
}

func identityCoverageBase() QueryPlan {
	return QueryPlan{
		Product:    "expense",
		Columns:    []string{"month"},
		Aggregates: []Aggregate{{Function: "sum", Column: "amount", Alias: "total"}},
		Filters: []Filter{
			{Column: "department", Op: "=", Value: "sales"},
			{Column: "amount", Op: ">", Value: json.Number("10")},
		},
		GroupBy: []string{"month"},
		OrderBy: []Order{{Column: "month", Direction: "asc"}},
		Limit:   10,
	}
}

func identityDigests(t *testing.T, plan QueryPlan) (v2, v4 string) {
	t.Helper()
	product := identityCoverageProduct()
	normalV2, err := NormalizeV2(plan, product)
	if err != nil {
		t.Fatalf("NormalizeV2(%+v): %v", plan, err)
	}
	normalV4, err := NormalizeV4(plan, product)
	if err != nil {
		t.Fatalf("NormalizeV4(%+v): %v", plan, err)
	}
	if v2, err = normalV2.Digest(); err != nil {
		t.Fatal(err)
	}
	if v4, err = normalV4.Digest(); err != nil {
		t.Fatal(err)
	}
	return v2, v4
}

func TestNormalFormIdentityCoverageDistinguishesEveryComponent(t *testing.T) {
	baseV2, baseV4 := identityDigests(t, identityCoverageBase())
	withFilter := func(index int, filter Filter) func(*QueryPlan) {
		return func(plan *QueryPlan) { plan.Filters[index] = filter }
	}
	ungrouped := func(plan *QueryPlan) {
		plan.Aggregates, plan.GroupBy = nil, nil
	}
	cases := []struct {
		name   string
		mutate func(*QueryPlan)
	}{
		{"offset", func(plan *QueryPlan) { plan.Offset = 10 }},
		{"limit", func(plan *QueryPlan) { plan.Limit = 20 }},
		{"no limit", func(plan *QueryPlan) { plan.Limit = 0 }},
		{"order direction", func(plan *QueryPlan) { plan.OrderBy[0].Direction = "desc" }},
		{"order key", func(plan *QueryPlan) { plan.OrderBy[0].Column = "total" }},
		{"operator <>", withFilter(1, Filter{Column: "amount", Op: "<>", Value: json.Number("10")})},
		{"operator <", withFilter(1, Filter{Column: "amount", Op: "<", Value: json.Number("10")})},
		{"operator <=", withFilter(1, Filter{Column: "amount", Op: "<=", Value: json.Number("10")})},
		{"operator >=", withFilter(1, Filter{Column: "amount", Op: ">=", Value: json.Number("10")})},
		{"operator =", withFilter(1, Filter{Column: "amount", Op: "=", Value: json.Number("10")})},
		{"operator IN", withFilter(1, Filter{Column: "amount", Op: "IN", Value: []any{json.Number("10")}})},
		{"operator NOT IN", withFilter(1, Filter{Column: "amount", Op: "NOT IN", Value: []any{json.Number("10")}})},
		{"operator LIKE", withFilter(0, Filter{Column: "department", Op: "LIKE", Value: "sales"})},
		{"literal value", withFilter(1, Filter{Column: "amount", Op: ">", Value: json.Number("20")})},
		{"literal column type", withFilter(1, Filter{Column: "days", Op: ">", Value: json.Number("10")})},
		{"IN member set", withFilter(1, Filter{Column: "amount", Op: "IN", Value: []any{json.Number("10"), json.Number("20")}})},
		{"drop a conjunct", func(plan *QueryPlan) { plan.Filters = plan.Filters[:1] }},
		{"drop the other conjunct", func(plan *QueryPlan) { plan.Filters = plan.Filters[1:] }},
		{"add a conjunct", func(plan *QueryPlan) {
			plan.Filters = append(plan.Filters, Filter{Column: "days", Op: "<", Value: json.Number("5")})
		}},
		{"aggregate function", func(plan *QueryPlan) { plan.Aggregates[0].Function = "min" }},
		{"aggregate argument", func(plan *QueryPlan) { plan.Aggregates[0].Column = "days" }},
		{"aggregate star", func(plan *QueryPlan) { plan.Aggregates[0] = Aggregate{Function: "count", Column: "*", Alias: "total"} }},
		{"group keys", func(plan *QueryPlan) {
			plan.GroupBy = []string{"month", "department"}
			plan.Columns = []string{"month", "department"}
		}},
		{"projection set (ungrouped)", func(plan *QueryPlan) {
			ungrouped(plan)
			plan.Columns = []string{"month", "department"}
		}},
	}
	seenV2 := map[string]string{baseV2: "base"}
	seenV4 := map[string]string{baseV4: "base"}
	for _, item := range cases {
		plan := identityCoverageBase()
		item.mutate(&plan)
		v2, v4 := identityDigests(t, plan)
		if previous, collides := seenV2[v2]; collides {
			t.Errorf("V2 digest of %q equals that of %q", item.name, previous)
		}
		if previous, collides := seenV4[v4]; collides {
			t.Errorf("V4 digest of %q equals that of %q", item.name, previous)
		}
		seenV2[v2], seenV4[v4] = item.name, item.name
	}
	// The projection-set case needs its own ungrouped baseline.
	plan := identityCoverageBase()
	ungrouped(&plan)
	ungroupedV2, ungroupedV4 := identityDigests(t, plan)
	if seenV2[ungroupedV2] != "" || seenV4[ungroupedV4] != "" {
		t.Errorf("ungrouped baseline collides with %q/%q", seenV2[ungroupedV2], seenV4[ungroupedV4])
	}
}

func TestNormalFormIdentityCoverageEquatesListedRewrites(t *testing.T) {
	baseV2, baseV4 := identityDigests(t, identityCoverageBase())
	cases := []struct {
		name   string
		mutate func(*QueryPlan)
		v2     bool // also equal under the V2 (raw-literal) normal form
	}{
		{"aggregate alias", func(plan *QueryPlan) { plan.Aggregates[0].Alias = "renamed" }, true},
		{"conjunct order", func(plan *QueryPlan) { plan.Filters[0], plan.Filters[1] = plan.Filters[1], plan.Filters[0] }, true},
		{"operator spelling", func(plan *QueryPlan) { plan.Filters[1].Op = " > " }, true},
		{"aggregate function case", func(plan *QueryPlan) { plan.Aggregates[0].Function = "SUM" }, true},
		{"order direction default", func(plan *QueryPlan) { plan.OrderBy[0].Direction = "" }, true},
		// V4 types literals under the column's SQL type: a JSON number and the
		// numeric string spell the same NUMERIC literal (V2 keeps raw JSON).
		{"typed literal spelling", func(plan *QueryPlan) { plan.Filters[1].Value = "10" }, false},
	}
	for _, item := range cases {
		plan := identityCoverageBase()
		item.mutate(&plan)
		v2, v4 := identityDigests(t, plan)
		if v4 != baseV4 {
			t.Errorf("V4 digest changes under the equivalent rewrite %q", item.name)
		}
		if item.v2 && v2 != baseV2 {
			t.Errorf("V2 digest changes under the equivalent rewrite %q", item.name)
		}
	}
	// A paginated plan is totally ordered by the stable entity key: spelling the
	// tie-break explicitly is the same query.
	pagedPlan := func(order ...Order) QueryPlan {
		return QueryPlan{Product: "expense", Columns: []string{"month", "id"}, OrderBy: order, Limit: 5, Offset: 5}
	}
	implicitV2, implicitV4 := identityDigests(t, pagedPlan(Order{Column: "month", Direction: "asc"}))
	explicitV2, explicitV4 := identityDigests(t, pagedPlan(Order{Column: "month", Direction: "asc"}, Order{Column: "id", Direction: "asc"}))
	if implicitV2 != explicitV2 || implicitV4 != explicitV4 {
		t.Error("the implicit stable tie-break key is not part of the paginated normal form")
	}
	// IN member order and duplicates are a set under V4.
	inPlan := func(values ...any) QueryPlan {
		plan := identityCoverageBase()
		plan.Filters[1] = Filter{Column: "amount", Op: "IN", Value: values}
		return plan
	}
	_, left := identityDigests(t, inPlan(json.Number("10"), json.Number("20")))
	_, right := identityDigests(t, inPlan(json.Number("20"), json.Number("10"), json.Number("20")))
	if left != right {
		t.Error("V4 digest depends on IN member order or duplicates")
	}
}

func identityRelationalDigest(t *testing.T, plan QueryPlan, products map[string]Product) string {
	t.Helper()
	compiled, err := CompileRelational(plan, products)
	if err != nil {
		t.Fatalf("CompileRelational: %v", err)
	}
	normal, err := SemanticNormalFormV4(plan, compiled, products)
	if err != nil {
		t.Fatalf("SemanticNormalFormV4: %v", err)
	}
	return normal.SHA256
}

func TestNormalFormIdentityCoverageJoinGraph(t *testing.T) {
	plan, products := compilerIdentityGroupedRelationalProbe()
	base := identityRelationalDigest(t, plan, products)
	clone := func() QueryPlan {
		copyPlan, _ := compilerIdentityGroupedRelationalProbe()
		return copyPlan
	}
	// Equivalent spellings of the same join graph.
	equal := map[string]QueryPlan{}
	swapped := clone()
	swapped.From.JoinMany.On[0].Left, swapped.From.JoinMany.On[0].Right = swapped.From.JoinMany.On[0].Right, swapped.From.JoinMany.On[0].Left
	equal["join edge operand order"] = swapped
	reordered := clone()
	reordered.From.JoinMany.Sources[0], reordered.From.JoinMany.Sources[1] = reordered.From.JoinMany.Sources[1], reordered.From.JoinMany.Sources[0]
	equal["join source order"] = reordered
	aliased := clone()
	aliased.Aggregates[0].Alias = "renamed_price"
	equal["aggregate alias"] = aliased
	for name, variant := range equal {
		if digest := identityRelationalDigest(t, variant, products); digest != base {
			t.Errorf("relational digest changes under the equivalent rewrite %q", name)
		}
	}
	// A different join edge is a different query.
	edge := clone()
	edge.From.JoinMany.On[0] = JoinPredicate{Left: "identity_lines.id", Right: "identity_orders.id"}
	if digest := identityRelationalDigest(t, edge, products); digest == base {
		t.Error("relational digest ignores the join edge")
	}
	// LIMIT/OFFSET are outside the online Join/Union fragment (CompileRelational
	// refuses them), so pagination identity only arises for single-product
	// plans, covered above.
}
