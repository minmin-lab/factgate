package gateway

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"math/rand"
	"sort"
	"strings"
	"testing"

	"taskbound.local/agent-data-gateway/evaluation/exposureoracle"
	"taskbound.local/agent-data-gateway/evaluation/generatedalgebra"
	"taskbound.local/agent-data-gateway/internal/dataconnector"
	"taskbound.local/agent-data-gateway/internal/exposure"
	"taskbound.local/agent-data-gateway/internal/ordinal"
	"taskbound.local/agent-data-gateway/internal/queryplan"
)

// V5 derivation oracle (E4b).
//
// The …RefinesV2Oracle tests in ordinal_derivation_test.go compare the V5
// ordinal derivation with the production V2 algebra (internal/exposure), on
// hand-written plans, and check only a V3 Outcome (no predicate footprint).
// This test is a differential oracle of its own:
//
//   - plans and fixtures come from the generated-plan campaign
//     (generatedalgebra.GeneratePlan / Fixtures) plus forced empty-result plans;
//   - each plan is compiled with queryplan.CompileOrdinal and derived by the
//     real ordinalDerivationSink, exactly as the Gateway wires it (visible
//     result, provenance rows, plan digest from NormalizeV4, predicate
//     footprint from BuildPredicateFootprint);
//   - Release and Dependency are compared with generatedalgebra.Evaluate, the
//     reference evaluator built on the independent exposureoracle (fact
//     identities are compared through exposureoracle.Hash, which re-encodes
//     every fact without production code);
//   - the Outcome side is checked against expectations computed here from the
//     plan alone: one atom per distinct (field, operator, canonical literal)
//     conjunct, exactly one composite per query (also for an empty result and
//     for a global aggregate over no rows), the composite's visible-row count,
//     atom count, predicate-set digest (recomputed from its definition) and
//     normal-form digest.
//
// What the test shares with production: the plan compiler and normal form
// (inputs to the deriver), the fixture's entity-key spelling, and the ordinal
// snapshot artifact the deriver reads. The PostgreSQL output it would see is
// computed here (three-valued filters, grouping with NULL as one group,
// aggregates as in the reference). Join, page, HAVING and derived-arithmetic
// plans are skipped (counted) because the single-product ordinal fixture does
// not model them.
func TestV5DerivationOracleGeneratedPlans(t *testing.T) {
	rng := rand.New(rand.NewSource(20261201))
	stats := map[string]int{}
	for fixtureIndex := 0; fixtureIndex < 12; fixtureIndex++ {
		expenses, departments := generatedalgebra.Fixtures(rng, 5+rng.Intn(30))
		var plans []generatedalgebra.Plan
		for len(plans) < 40 {
			plan := generatedalgebra.GeneratePlan(rng)
			if reason := v5OracleUnsupported(plan); reason != "" {
				stats["skipped_"+reason]++
				continue
			}
			plans = append(plans, plan)
		}
		impossible := generatedalgebra.Predicate{Field: "expense.days", Op: "<", Literal: int64(0)}
		plans = append(plans,
			generatedalgebra.Plan{Kind: "project", Project: []string{"expense.amount"},
				Predicates: []generatedalgebra.Predicate{impossible}},
			generatedalgebra.Plan{Kind: "global", Predicates: []generatedalgebra.Predicate{impossible},
				Aggregates: []generatedalgebra.Aggregate{{Function: "count", Field: "*", OutputID: "items", OutputType: "bigint"}}},
			generatedalgebra.Plan{Kind: "group", GroupField: "expense.department", GroupKeyVisible: true,
				Predicates: []generatedalgebra.Predicate{impossible},
				Aggregates: []generatedalgebra.Aggregate{{Function: "sum", Field: "expense.amount", OutputID: "total", OutputType: "numeric"}}},
		)
		for planIndex, plan := range plans {
			label := fmt.Sprintf("fixture %d plan %d (%s, %d predicates)", fixtureIndex, planIndex, plan.Kind, len(plan.Predicates))
			v5OracleCheckPlan(t, label, expenses, departments, plan, stats)
		}
	}
	for _, key := range []string{"plans_project", "plans_group", "plans_global", "with_predicates", "hidden_group_key",
		"empty_project", "empty_global", "empty_group", "atoms"} {
		if stats[key] == 0 {
			t.Errorf("coverage: no %s (%v)", key, stats)
		}
	}
	t.Logf("V5 derivation oracle: %v", stats)
}

func v5OracleUnsupported(plan generatedalgebra.Plan) string {
	switch {
	case plan.Join:
		return "join"
	case plan.Page != nil:
		return "page"
	case plan.Having != nil:
		return "having"
	case len(plan.Derived) > 0:
		return "derived"
	}
	return ""
}

func v5OracleProduct() queryplan.Product {
	return queryplan.Product{
		Name: "expenses", Columns: map[string]struct{}{"id": {}, "department": {}, "amount": {}, "days": {}},
		AllowedAggregates: map[string]struct{}{"count": {}, "sum": {}, "min": {}, "max": {}, "avg": {}},
		ColumnTypes:       map[string]string{"id": "bigint", "department": "text", "amount": "numeric", "days": "bigint"},
		ColumnCollations:  map[string]string{"department": "C"},
		CollationVersions: map[string]string{"department": "builtin"},
		SourceNamespace:   "travel.expense", Snapshot: "snapshot-gen", StableRole: "expense", StableEntityKey: []string{"id"},
		SnapshotPublication: "expense-publication-gen", SidecarManifestDigest: strings.Repeat("b", 64),
	}
}

func v5OracleColumn(fieldID string) string { return strings.TrimPrefix(fieldID, "expense.") }

func v5OracleQueryPlan(product queryplan.Product, plan generatedalgebra.Plan) queryplan.QueryPlan {
	result := queryplan.QueryPlan{Product: product.Name}
	for _, predicate := range plan.Predicates {
		var value any = predicate.Literal
		if number, ok := predicate.Literal.(int64); ok {
			value = json.Number(fmt.Sprint(number))
		}
		result.Filters = append(result.Filters, queryplan.Filter{Column: v5OracleColumn(predicate.Field), Op: predicate.Op, Value: value})
	}
	switch plan.Kind {
	case "project":
		for _, field := range plan.Project {
			result.Columns = append(result.Columns, v5OracleColumn(field))
		}
	case "group":
		result.GroupBy = []string{v5OracleColumn(plan.GroupField)}
		if plan.GroupKeyVisible {
			result.Columns = []string{v5OracleColumn(plan.GroupField)}
		}
	}
	for _, aggregate := range plan.Aggregates {
		column := "*"
		if aggregate.Field != "*" {
			column = v5OracleColumn(aggregate.Field)
		}
		result.Aggregates = append(result.Aggregates, queryplan.Aggregate{Function: aggregate.Function, Column: column,
			Alias: aggregate.OutputID, Distinct: aggregate.Distinct})
	}
	return result
}

// v5OracleKeeps is PostgreSQL's WHERE over the closed fragment: a conjunct
// with a NULL operand is UNKNOWN and rejects the row.
func v5OracleKeeps(row map[string]any, predicates []generatedalgebra.Predicate) bool {
	for _, predicate := range predicates {
		value := row[v5OracleColumn(predicate.Field)]
		if value == nil {
			return false
		}
		var order int
		switch typed := value.(type) {
		case string:
			order = strings.Compare(typed, predicate.Literal.(string))
		default:
			left, right := new(big.Rat), new(big.Rat)
			left.SetString(fmt.Sprint(typed))
			right.SetString(fmt.Sprint(predicate.Literal))
			order = left.Cmp(right)
		}
		keep := map[string]bool{"=": order == 0, "<>": order != 0, "<": order < 0, "<=": order <= 0, ">": order > 0, ">=": order >= 0}[predicate.Op]
		if !keep {
			return false
		}
	}
	return true
}

// v5OracleAggregate computes one aggregate as PostgreSQL returns it (the
// reference evaluator's value convention).
func v5OracleAggregate(spec queryplan.OrdinalAggregateSpec, members []map[string]any) any {
	if spec.InputKind != "field" {
		return int64(len(members))
	}
	var values []*big.Rat
	for _, member := range members {
		value := member[v5OracleColumn(spec.Input.FieldID)]
		if value == nil {
			continue
		}
		number := new(big.Rat)
		number.SetString(fmt.Sprint(value))
		values = append(values, number)
	}
	switch strings.ToLower(spec.Function) {
	case "count":
		if spec.Distinct {
			seen := map[string]struct{}{}
			for _, value := range values {
				seen[value.RatString()] = struct{}{}
			}
			return int64(len(seen))
		}
		return int64(len(values))
	case "sum", "avg":
		if len(values) == 0 {
			return nil
		}
		total := new(big.Rat)
		for _, value := range values {
			total.Add(total, value)
		}
		if strings.ToLower(spec.Function) == "sum" {
			return total.RatString()
		}
		mean := new(big.Rat).Quo(total, big.NewRat(int64(len(values)), 1))
		if mean.IsInt() {
			return mean.RatString()
		}
		return strings.TrimRight(strings.TrimRight(mean.FloatString(16), "0"), ".")
	case "min", "max":
		if len(values) == 0 {
			return nil
		}
		best := values[0]
		for _, value := range values[1:] {
			if (spec.Function == "min" && value.Cmp(best) < 0) || (spec.Function == "max" && value.Cmp(best) > 0) {
				best = value
			}
		}
		return best.RatString()
	}
	return nil
}

func v5OracleCheckPlan(t *testing.T, label string, expenses, departments generatedalgebra.Relation,
	plan generatedalgebra.Plan, stats map[string]int) {
	t.Helper()
	product := v5OracleProduct()
	queryPlan := v5OracleQueryPlan(product, plan)
	compiled, err := queryplan.CompileOrdinal(queryPlan, product)
	if err != nil {
		t.Fatalf("%s: CompileOrdinal(%+v): %v", label, queryPlan, err)
	}
	source := compiled.OrdinalProgram.Sources[0]
	raw := make([]map[string]any, len(expenses.Rows))
	for index, row := range expenses.Rows {
		raw[index] = map[string]any{"id": int64(index + 1)}
		for fieldID, value := range row.Values {
			raw[index][v5OracleColumn(fieldID)] = value
		}
	}
	fixture := newOrdinalDerivationFixture(t, compiled.OrdinalProgram, raw)
	program := fixture.program

	// The reference sees the same rows under the Catalog entity keys the
	// snapshot uses, and the single-product field IDs (the column names the
	// ordinal program binds), so that both sides name the same facts; these
	// are input identities, not accounting results.
	reference := generatedalgebra.Relation{Name: expenses.Name, SourceNamespace: expenses.SourceNamespace,
		Snapshot: expenses.Snapshot, StableRole: expenses.StableRole}
	for _, field := range expenses.Fields {
		reference.Fields = append(reference.Fields, generatedalgebra.Field{ID: v5OracleColumn(field.ID), SQLType: field.SQLType})
	}
	for index, row := range expenses.Rows {
		values := map[string]any{}
		for fieldID, value := range row.Values {
			values[v5OracleColumn(fieldID)] = value
		}
		reference.Rows = append(reference.Rows, generatedalgebra.Row{EntityKey: ordinalFixtureEntityKey(t, source, raw[index]), Values: values})
	}
	referencePlan := plan
	referencePlan.Predicates = nil
	for _, predicate := range plan.Predicates {
		predicate.Field = v5OracleColumn(predicate.Field)
		referencePlan.Predicates = append(referencePlan.Predicates, predicate)
	}
	referencePlan.Project = nil
	for _, field := range plan.Project {
		referencePlan.Project = append(referencePlan.Project, v5OracleColumn(field))
	}
	referencePlan.GroupField = v5OracleColumn(plan.GroupField)
	referencePlan.Aggregates = nil
	for _, aggregate := range plan.Aggregates {
		if aggregate.Field != "*" {
			aggregate.Field = v5OracleColumn(aggregate.Field)
		}
		referencePlan.Aggregates = append(referencePlan.Aggregates, aggregate)
	}
	want, err := generatedalgebra.Evaluate(reference, departments, referencePlan)
	if err != nil {
		t.Fatalf("%s: reference: %v", label, err)
	}

	// PostgreSQL's visible result and provenance stream.
	var kept []int
	for index, row := range raw {
		if v5OracleKeeps(row, plan.Predicates) {
			kept = append(kept, index)
		}
	}
	var visible dataconnector.Result
	var provenance []ordinalProvenanceInput
	switch plan.Kind {
	case "project":
		rows := make([]map[string]any, len(kept))
		for position, index := range kept {
			rows[position] = raw[index]
			provenance = append(provenance, ordinalProvenanceInput{row: index, branch: -1})
		}
		visible = scanVisibleResult(t, program, rows)
	case "global":
		members := make([]map[string]any, len(kept))
		for position, index := range kept {
			members[position] = raw[index]
			provenance = append(provenance, ordinalProvenanceInput{row: index, branch: -1})
		}
		values := map[string]any{}
		for _, aggregate := range program.Aggregates {
			values[aggregate.ResultAlias] = v5OracleAggregate(aggregate, members)
		}
		visible = ordinalVisibleResult(program, []map[string]any{values})
	case "group":
		column := v5OracleColumn(plan.GroupField)
		groups := map[string][]int{}
		var order []string
		groupKey := func(value any) string {
			if value == nil {
				return "\x00null"
			}
			return "v" + fmt.Sprint(value)
		}
		for _, index := range kept {
			key := groupKey(raw[index][column])
			if _, present := groups[key]; !present {
				order = append(order, key)
			}
			groups[key] = append(groups[key], index)
		}
		sort.Strings(order)
		var rows []map[string]any
		for _, key := range order {
			members := make([]map[string]any, len(groups[key]))
			for position, index := range groups[key] {
				members[position] = raw[index]
				provenance = append(provenance, ordinalProvenanceInput{row: index, branch: -1})
			}
			values := map[string]any{}
			for _, group := range program.Groups {
				values[group.ResultAlias] = members[0][column]
			}
			for _, aggregate := range program.Aggregates {
				values[aggregate.ResultAlias] = v5OracleAggregate(aggregate, members)
			}
			rows = append(rows, values)
		}
		visible = ordinalVisibleResult(program, rows)
		if !plan.GroupKeyVisible {
			stats["hidden_group_key"]++
		}
	}

	normal, err := queryplan.NormalizeV4(queryPlan, product)
	if err != nil {
		t.Fatalf("%s: NormalizeV4: %v", label, err)
	}
	planDigest, err := normal.Digest()
	if err != nil {
		t.Fatal(err)
	}
	footprint, err := queryplan.BuildPredicateFootprint(queryPlan, queryplan.PredicateBindings{
		CatalogSHA256: strings.Repeat("a", 64), Products: map[queryplan.PredicateProductKey]queryplan.Product{
			{Role: product.StableRole, Product: product.Name}: product}}, strings.Repeat("e", 64), queryplan.PredicateLimits{})
	if err != nil {
		t.Fatalf("%s: BuildPredicateFootprint: %v", label, err)
	}

	sink := &ordinalDerivationSink{program: program, indexes: fixture.indexes(), planDigest: planDigest,
		predicateFootprint: &footprint}
	ctx := context.Background()
	if err := sink.VisibleResult(ctx, visible); err != nil {
		t.Fatalf("%s: VisibleResult: %v", label, err)
	}
	if err := sink.Begin(ctx, fixture.columns); err != nil {
		t.Fatalf("%s: Begin: %v", label, err)
	}
	for _, input := range provenance {
		if err := sink.Row(ctx, fixture.provenanceValues(t, input)); err != nil {
			t.Fatalf("%s: Row: %v", label, err)
		}
	}
	effect, err := sink.Finish()
	if err != nil {
		t.Fatalf("%s: Finish: %v", label, err)
	}

	// Release and Dependency against the independent reference.
	release, err := ordinal.Decode(effect.Release, fixture.artifact.Cold)
	if err != nil {
		t.Fatal(err)
	}
	for _, fact := range effect.DerivedRelease {
		if err := release.Add(fact); err != nil {
			t.Fatal(err)
		}
	}
	influence, err := ordinal.Decode(effect.Influence, fixture.artifact.Cold)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct {
		name string
		got  exposure.FactSet
		want map[string]exposureoracle.Fact
	}{{"Release", release, want.Release}, {"Dependency", influence, want.Influence}} {
		values, err := item.got.Values()
		if err != nil {
			t.Fatal(err)
		}
		got, err := v5OracleFacts(values)
		if err != nil {
			t.Fatalf("%s: %s: %v", label, item.name, err)
		}
		// Strict for every plan: the reference's grouped count(*) witness is
		// the member rows' own witness (V5 is normative, decision 2026-12-01),
		// so the former relaxation for that fact is gone.
		wantSet := item.want
		if missing, extra := v5OracleDiff(got, wantSet); len(missing)+len(extra) != 0 {
			t.Fatalf("%s: %s differs from the reference: missing %d %v, extra %d %v\nplan %+v", label, item.name,
				len(missing), v5OracleHead(missing), len(extra), v5OracleHead(extra), queryPlan)
		}
	}

	// Outcome: atoms and exactly one composite.
	type atomKey struct{ field, operator, literal string }
	expectedAtoms := map[atomKey]struct{}{}
	operatorNames := map[string]string{"=": "EQ", "<>": "NE", "<": "LT", "<=": "LE", ">": "GT", ">=": "GE"}
	for _, predicate := range plan.Predicates {
		sqlType := product.ColumnTypes[v5OracleColumn(predicate.Field)]
		canonical, err := generatedalgebra.CanonicalValue(sqlType, predicate.Literal)
		if err != nil {
			t.Fatal(err)
		}
		expectedAtoms[atomKey{v5OracleColumn(predicate.Field), operatorNames[predicate.Op], canonical}] = struct{}{}
	}
	var composites []exposure.FactID
	gotAtoms := map[atomKey]struct{}{}
	var atomFacts []exposure.FactID
	for _, fact := range effect.Outcome {
		switch fact.Kind {
		case exposure.FactCompositeOutcome:
			composites = append(composites, fact)
		case exposure.FactPredicateAtom:
			field := fact.PublicFieldID[strings.LastIndex(fact.PublicFieldID, ".")+1:]
			gotAtoms[atomKey{field, fact.Operator, fact.CanonicalLiteral}] = struct{}{}
			atomFacts = append(atomFacts, fact)
		default:
			t.Fatalf("%s: unexpected Outcome fact kind %q", label, fact.Kind)
		}
	}
	if len(composites) != 1 {
		t.Fatalf("%s: %d composite Outcome facts, want exactly 1 (visible rows %d)", label, len(composites), visible.RowCount)
	}
	if len(gotAtoms) != len(expectedAtoms) || len(atomFacts) != len(expectedAtoms) {
		t.Fatalf("%s: atoms %v, want %v", label, gotAtoms, expectedAtoms)
	}
	for key := range expectedAtoms {
		if _, present := gotAtoms[key]; !present {
			t.Fatalf("%s: atom %+v missing (got %v)", label, key, gotAtoms)
		}
	}
	composite := composites[0]
	if composite.VisibleRows != visible.RowCount || composite.PredicateAtomCount != int64(len(expectedAtoms)) ||
		composite.QueryNormalFormSHA256 != planDigest || composite.PredicateSetSHA256 != v5OraclePredicateSet(t, atomFacts) {
		t.Fatalf("%s: composite %+v (visible rows %d, atoms %d, plan %s)", label, composite, visible.RowCount, len(expectedAtoms), planDigest)
	}
	for _, atom := range atomFacts {
		if atom.PredicateContextSHA256 != composite.PredicateContextSHA256 {
			t.Fatalf("%s: atom context %s differs from composite context %s", label, atom.PredicateContextSHA256, composite.PredicateContextSHA256)
		}
	}

	stats["plans_"+plan.Kind]++
	stats["atoms"] += len(expectedAtoms)
	if len(plan.Predicates) > 0 {
		stats["with_predicates"]++
	}
	if len(kept) == 0 {
		stats["empty_"+plan.Kind]++
	}
}

func v5OracleFacts(facts []exposure.FactID) (map[string]exposureoracle.Fact, error) {
	result := make(map[string]exposureoracle.Fact, len(facts))
	for _, fact := range facts {
		bindings := make([]exposureoracle.SnapshotBinding, 0, len(fact.SnapshotBundle))
		for _, binding := range fact.SnapshotBundle {
			bindings = append(bindings, exposureoracle.SnapshotBinding{SourceNamespace: binding.SourceNamespace, Snapshot: binding.Snapshot})
		}
		converted := exposureoracle.Fact{Profile: fact.Profile, Kind: string(fact.Kind), Snapshot: fact.Snapshot,
			EntityKey: fact.EntityKey, Field: fact.Field, SourceNamespace: fact.SourceNamespace,
			SQLType: fact.SQLType, CanonicalValue: fact.CanonicalValue, SnapshotBundle: bindings,
			OutputRowKey: fact.OutputRowKey, NormalizedExpression: fact.NormalizedExpression,
			WitnessCommitment: fact.WitnessCommitment}
		productionHash, err := fact.Hash()
		if err != nil {
			return nil, err
		}
		if oracleHash := exposureoracle.Hash(converted); oracleHash != productionHash {
			return nil, fmt.Errorf("independent hash %s differs from production hash %s for %+v", oracleHash, productionHash, converted)
		}
		result[exposureoracle.Key(converted)] = converted
	}
	return result, nil
}

func v5OracleDiff(got, want map[string]exposureoracle.Fact) (missing, extra []string) {
	for key, fact := range want {
		if _, present := got[key]; !present {
			missing = append(missing, v5OracleDescribe(fact))
		}
	}
	for key, fact := range got {
		if _, present := want[key]; !present {
			extra = append(extra, v5OracleDescribe(fact))
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	return missing, extra
}

func v5OracleHead(values []string) []string {
	if len(values) > 4 {
		return values[:4]
	}
	return values
}

// v5OraclePredicateSet recomputes the composite's predicate-set commitment from
// its definition (domain, big-endian count, sorted distinct atom hashes).
func v5OraclePredicateSet(t *testing.T, atoms []exposure.FactID) string {
	t.Helper()
	unique := map[string][]byte{}
	for _, atom := range atoms {
		hash, err := atom.Hash()
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := hex.DecodeString(hash)
		unique[hash] = raw
	}
	ordered := make([][]byte, 0, len(unique))
	for _, raw := range unique {
		ordered = append(ordered, raw)
	}
	sort.Slice(ordered, func(i, j int) bool { return bytes.Compare(ordered[i], ordered[j]) < 0 })
	digest := sha256.New()
	digest.Write([]byte("TASKGATE-PREDICATE-SET-V1\x00"))
	var count [8]byte
	binary.BigEndian.PutUint64(count[:], uint64(len(ordered)))
	digest.Write(count[:])
	for _, raw := range ordered {
		digest.Write(raw)
	}
	return hex.EncodeToString(digest.Sum(nil))
}

func v5OracleDescribe(fact exposureoracle.Fact) string {
	short := func(value string) string {
		if len(value) > 12 {
			return value[:12]
		}
		return value
	}
	return fmt.Sprintf("%s:%s%s=%s@%s/w%s", fact.Kind, fact.Field, fact.NormalizedExpression, fact.CanonicalValue,
		short(fact.OutputRowKey+fact.EntityKey), short(fact.WitnessCommitment))
}
