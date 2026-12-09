#!/usr/bin/env python3
"""Freeze the mutant catalogue into patch files.

Each mutant is a list of exact (old, new) text edits against one production
file of the current tree. Every `old` must occur exactly once in that file, so
a mutant cannot silently land on the wrong site. The script writes
patches/<id>.patch (unified diff, a/ b/ prefixes, applied with `git apply`)
and mutants.json (metadata plus the SHA-256 of each patch). It never edits
the source tree.

Usage: python3 evaluation/mutation/gen_patches.py [--root .]
"""

import argparse
import difflib
import hashlib
import json
import os
import sys

AV2 = "internal/exposure/algebra_v2.go"
FACT = "internal/exposure/fact.go"
NF = "internal/queryplan/normalform.go"
PF = "internal/queryplan/predicate_footprint.go"
ORD = "internal/gateway/ordinal_derivation.go"
BM = "internal/ordinal/bitmap.go"
OE = "internal/control/ordinal_exposure.go"
OE5 = "internal/control/ordinal_exposure_v5.go"
BUD = "internal/control/budget.go"

# (id, category, file, function, description, [(old, new), ...])
MUTANTS = [
    # --- Dependency omissions -------------------------------------------------
    ("m01", "dep-omit", AV2, "SelectV2",
     "selection no longer charges the predicate cells of accepted rows",
     [("for _, field := range predicateFields {", "for _, field := range predicateFields[:0] {")]),
    ("m02", "dep-omit", AV2, "JoinOnV2",
     "join no longer charges the join-key cells of matched pairs",
     [("for index := range predicates {", "for index := range predicates[:0] {")]),
    ("m03", "dep-omit", AV2, "AggregateFromResultsV2",
     "group row support omits the group-key cells (hidden group key not charged)",
     [("// with ordinary multiplicity-preserving addition.\n\t\t\tfor _, field := range groupFields {",
       "// with ordinary multiplicity-preserving addition.\n\t\t\tfor _, field := range groupFields[:0] {")]),
    ("m04", "dep-omit", AV2, "AggregateFromResultsV2",
     "aggregate output omits its argument cells (SUM/MIN/COUNT(col) argument not charged)",
     [("support.MergeChecked(member.Cells[spec.Field].Support)", "support.MergeChecked(newEmptyFactSet())"),
      ("witness.Merge(member.Cells[spec.Field].Witness)", "witness.Merge(make(WitnessMultiset))")]),
    ("m05", "dep-omit", AV2, "ObserveV2",
     "observation charges only visible cells, not the row support (row fact, predicate and key cells)",
     [("if err := influence.MergeChecked(row.RowSupport); err != nil {",
       "if err := influence.MergeChecked(newEmptyFactSet()); err != nil {")]),
    ("m06", "dep-omit", AV2, "ScanV2",
     "scan forgets the base row fact in row support and witness",
     [("rowSupport, _ := NewFactSet(rowFact)", "rowSupport, _ := NewFactSet()"),
      ("rowWitness, _ := NewWitness(rowFact)", "rowWitness, _ := NewWitness()\n\t\t_ = rowFact")]),
    ("m07", "dep-omit", AV2, "unionDistinctRowDependencyV2",
     "UNION DISTINCT no longer charges the equivalence (all-field) cells of each input row",
     [("for _, field := range fields {\n\t\tcell := source.Cells[field.ID]",
       "for _, field := range fields[:0] {\n\t\tcell := source.Cells[field.ID]")]),
    ("m08", "dep-omit", AV2, "AggregateFromResultsV2",
     "COUNT(*) output omits the member row support",
     [("if err := support.MergeChecked(member.RowSupport); err != nil {",
       "if err := support.MergeChecked(newEmptyFactSet()); err != nil {"),
      ("if err := witness.Merge(member.RowWitness); err != nil {",
       "if err := witness.Merge(make(WitnessMultiset)); err != nil {")]),
    ("m09", "dep-omit", ORD, "ordinalDeriver.acceptGrouped",
     "V5 ordinal path charges a group-key cell only when the key is visible",
     [("\t\tif err := cell.witness.addSupport(d.influence); err != nil {\n\t\t\treturn err\n\t\t}\n\t\tif ordinalVisibleField(d.program.Visible, group.Field.FieldID) {",
       "\t\tif ordinalVisibleField(d.program.Visible, group.Field.FieldID) {")]),
    ("m10", "dep-omit", ORD, "ordinalDeriver.acceptGrouped",
     "V5 ordinal path forgets the member row witness (row fact and leaf predicate cells) for grouped rows",
     [("\tif err := member.row.addSupport(d.influence); err != nil {\n\t\treturn err\n\t}\n\tfor _, group := range d.program.Groups {",
       "\tfor _, group := range d.program.Groups {")]),
    ("m11", "dep-omit", ORD, "ordinalDeriver.acceptGrouped",
     "V5 ordinal path does not charge the aggregate argument cells",
     [("if err := input.addSupport(d.influence); err != nil {",
       "if err := input.addSupport(ordinal.NewBuilder()); err != nil {")]),
    ("m12", "dep-omit", ORD, "newOrdinalDeriver",
     "V5 ordinal path drops leaf predicate fields from the row dependency",
     [("uniqueOrdinalPredicateFields(source.LeafPredicates)", "uniqueOrdinalPredicateFields(source.LeafPredicates[:0])")]),
    ("m13", "dep-omit", ORD, "ordinalDeriver.commitUngrouped",
     "V5 ordinal path forgets the row witness of ungrouped output rows",
     [("func (d *ordinalDeriver) commitUngrouped(member ordinalMember, cells []ordinalPreparedCell) error {\n\tif err := member.row.addSupport(d.influence); err != nil {\n\t\treturn err\n\t}\n",
       "func (d *ordinalDeriver) commitUngrouped(member ordinalMember, cells []ordinalPreparedCell) error {\n")]),
    # --- Dependency over-inclusion -------------------------------------------
    ("m14", "dep-over", AV2, "ObserveV2",
     "observation charges the support of every cell of an output row, not only visible columns",
     [("if err := influence.MergeChecked(row.RowSupport); err != nil {",
       "for _, hidden := range row.Cells {\n\t\t\t_ = influence.MergeChecked(hidden.Support)\n\t\t}\n\t\tif err := influence.MergeChecked(row.RowSupport); err != nil {")]),
    ("m15", "dep-over", AV2, "PageV2",
     "page also returns and charges every row before the offset (non-output prefix)",
     [("for _, row := range input.Rows[start:end] {", "for _, row := range input.Rows[0:end] {")]),
    ("m16", "dep-over", AV2, "SelectV2",
     "selection keeps rows whose predicate is UNKNOWN (NULL treated as TRUE)",
     [("if predicate(source) != SQLTrue {", "if predicate(source) == SQLFalse {")]),
    # --- Result identity errors ----------------------------------------------
    ("m17", "result-id", FACT, "FactID.CanonicalPayload",
     "derived fact identity omits the value",
     [("\t\twriteCanonicalString(&payload, f.CanonicalValue)\n\t\twriteCanonicalString(&payload, f.WitnessCommitment)\n",
       "\t\twriteCanonicalString(&payload, f.WitnessCommitment)\n")]),
    ("m18", "result-id", FACT, "FactID.CanonicalPayload",
     "derived fact identity omits the output row key",
     [("\t\twriteCanonicalString(&payload, f.OutputRowKey)\n", "")]),
    ("m19", "result-id", FACT, "FactID.CanonicalPayload",
     "derived fact identity omits the witness commitment",
     [("\t\twriteCanonicalString(&payload, f.WitnessCommitment)\n", "")]),
    ("m20", "result-id", FACT, "FactID.CanonicalPayload",
     "base cell identity omits the value (a changed value reuses the old fact)",
     [("\t\twriteCanonicalString(&payload, f.SQLType)\n\t\twriteCanonicalString(&payload, f.CanonicalValue)\n\tcase FactDerived:",
       "\t\twriteCanonicalString(&payload, f.SQLType)\n\tcase FactDerived:")]),
    ("m21", "result-id", AV2, "UnionDistinctV2",
     "UNION DISTINCT keeps the first branch's base release fact even when the merged branches carry different facts",
     [("if cell.ReleaseFact == nil || !sameFactV2(*cell.ReleaseFact, sourceFact) {",
       "if cell.ReleaseFact == nil || sourceFact.Kind == \"\" {")]),
    ("m22", "result-id", AV2, "AggregateFromResultsV2",
     "a visible group key reuses the first member's base cell fact instead of a derived group fact",
     [("Expression: fieldDefinitionV2(result, field).Expression}",
       "Expression: fieldDefinitionV2(result, field).Expression, ReleaseFact: members[0].Cells[field].ReleaseFact}")]),
    ("m23", "result-id", AV2, "WitnessMultiset.Merge",
     "witness merge takes the maximum multiplicity instead of adding (join/group fan-out lost in witness)",
     [("func (w WitnessMultiset) Merge(other WitnessMultiset) error {\n\tfor _, item := range other {",
       "func (w WitnessMultiset) Merge(other WitnessMultiset) error {\n\treturn w.MergeMax(other)\n}\n\nfunc (w WitnessMultiset) mergeAdd(other WitnessMultiset) error {\n\tfor _, item := range other {")]),
    # --- Outcome errors -------------------------------------------------------
    ("m24", "outcome", ORD, "ordinalDeriver.Finish",
     "V5 outcome omits the query/result composite when the result is empty",
     [("candidate := append(append([]exposure.FactID(nil), d.predicateFootprint.Atoms...), composite)",
       "candidate := append([]exposure.FactID(nil), d.predicateFootprint.Atoms...)\n\t\tif d.visible.RowCount > 0 {\n\t\t\tcandidate = append(candidate, composite)\n\t\t}")]),
    ("m25", "outcome", ORD, "ordinalDeriver.Finish",
     "V5 outcome drops the predicate atoms and keeps only the composite",
     [("candidate := append(append([]exposure.FactID(nil), d.predicateFootprint.Atoms...), composite)",
       "candidate := []exposure.FactID{composite}")]),
    ("m26", "outcome", PF, "atomOperatorAndValues",
     "NOT IN atoms are emitted with operator EQ (collapses IN and NOT IN atoms)",
     [("case \"NOT IN\":\n\t\top = \"NE\"", "case \"NOT IN\":\n\t\top = \"EQ\"")]),
    ("m27", "outcome", PF, "atomOperatorAndValues",
     "IN emits an atom only for its first literal",
     [("return op, values, nil", "return op, values[:1], nil")]),
    ("m29", "outcome", OE5, "settleV5ExposureMeasuredTx",
     "Outcome charge counts every candidate (a replayed composite/atom is charged again)",
     [("int64(len(novelHashes))\n", "int64(len(candidateHashes))\n")]),
    # --- Normal-form errors ---------------------------------------------------
    ("m30", "normal-form", NF, "NormalizeV2",
     "filter operator dropped from the normal form for comparison operators",
     [("SQLType: typeName, Op: op, Value: value})", "SQLType: typeName, Op: strings.TrimRight(op, \"<>=!\"), Value: value})")]),
    ("m31", "normal-form", NF, "NormalizeV2",
     "filter literal encoded only by its length (distinct literals collapse)",
     [("SQLType: typeName, Op: op, Value: value})",
       "SQLType: typeName, Op: op, Value: json.RawMessage(fmt.Sprintf(\"%d\", len(value)))})")]),
    ("m32", "normal-form", NF, "NormalizeV2",
     "filter literal type dropped from the normal form",
     [("SQLType: typeName, Op: op, Value: value})", "SQLType: typeName[:0], Op: op, Value: value})")]),
    ("m33", "normal-form", NF, "NormalizeV2",
     "only the first conjunct of the WHERE clause enters the normal form",
     [("for _, filter := range plan.Filters {\n\t\tvalue, err := canonicalJSON(filter.Value)",
       "for index, filter := range plan.Filters {\n\t\tif index > 0 {\n\t\t\tbreak\n\t\t}\n\t\tvalue, err := canonicalJSON(filter.Value)")]),
    ("m34", "normal-form", NF, "NormalizeV2",
     "filters are not sorted (conjunct order splits equivalent queries)",
     [("Op: op, Value: value})\n\t}\n\tsort.Slice(result.Filters, func(i, j int) bool {",
       "Op: op, Value: value})\n\t}\n\tsort.Slice(result.Filters[:0], func(i, j int) bool {")]),
    ("m35", "normal-form", NF, "NormalizeV2",
     "aggregate function name is not case-normalized (COUNT vs count split)",
     [("\t\tfunction := strings.ToLower(strings.TrimSpace(aggregate.Function))\n\t\tvar expression string",
       "\t\tfunction := strings.TrimSpace(aggregate.Function)\n\t\tvar expression string")]),
    ("m36", "normal-form", NF, "NormalizeV2",
     "OFFSET is not part of the normal form (different pages share one identity)",
     [("Limit: plan.Limit, Offset: plan.Offset,", "Limit: plan.Limit,")]),
    # --- Set / ledger errors --------------------------------------------------
    ("m37", "ledger", FACT, "MergeObservations",
     "observation merge replaces the Release set instead of unioning it",
     [("\t\tset, _ := NewFactSet(normalized.Release...)\n",
       "\t\tset, _ := NewFactSet(normalized.Release...)\n\t\trelease = newEmptyFactSet()\n")]),
    ("m38", "ledger", OE, "exceedsOrdinalLimit",
     "Release limit check is off by one (>= instead of >)",
     [("delta.ReleaseFacts > rootLimits.ReleaseFacts-used.ReleaseFacts ||",
       "delta.ReleaseFacts >= rootLimits.ReleaseFacts-used.ReleaseFacts ||")]),
    ("m39", "ledger", OE, "exceedsOrdinalLimit",
     "Outcome dimension is never checked",
     [("(delta.OutcomeFacts > 0 && (delta.OutcomeFacts > rootLimits.OutcomeFacts-used.OutcomeFacts ||",
       "(delta.OutcomeFacts < 0 && (delta.OutcomeFacts > rootLimits.OutcomeFacts-used.OutcomeFacts ||")]),
    ("m40", "ledger", OE, "exceedsOrdinalLimit",
     "Dependency limit uses the larger of task and root grant (a tighter task grant is ignored)",
     [("delta.InfluenceFacts > taskLimits.InfluenceFacts-used.InfluenceFacts)",
       "delta.InfluenceFacts > max(taskLimits.InfluenceFacts, rootLimits.InfluenceFacts)-used.InfluenceFacts)")]),
    ("m41", "ledger", OE5, "settleV5ExposureMeasuredTx",
     "Dependency novelty computed against the Release root set (wrong root)",
     [("normalized.influence, rootInfluence)", "normalized.influence, rootRelease)")]),
    ("m42", "ledger", OE5, "settleV5ExposureMeasuredTx",
     "merged Release root set replaces the old root instead of unioning",
     [("unionOrdinalSet(normalized.dictionarySet, rootRelease, normalized.release)",
       "unionOrdinalSet(normalized.dictionarySet, emptyOrdinalSetV5(), normalized.release)")]),
    ("m43", "ledger", BUD, "settleBudgetTx",
     "a released (refused, never executed) reservation is charged one query",
     [("if status == QueryCompleted || status == QueryFailed || status == QueryIndeterminate {\n\t\tchargedQueries = 1",
       "if status == QueryCompleted || status == QueryFailed || status == QueryIndeterminate || status == QueryReleased {\n\t\tchargedQueries = 1")]),
    # --- Representation errors ------------------------------------------------
    ("m44", "representation", BM, "BitmapSet.Difference",
     "ordinal set difference uses AND instead of ANDNOT",
     [("bitmap.AndNot(right)", "bitmap.And(right)")]),
    ("m45", "representation", BM, "BitmapSet.Union",
     "ordinal set union replaces a shared segment instead of OR-ing it",
     [("if left := result[key]; left != nil {\n\t\t\tleft.Or(right)",
       "if left := result[key]; left != nil && len(result) < 0 {\n\t\t\tleft.Or(right)")]),
    ("m46", "representation", FACT, "FactID.CanonicalPayloadHash",
     "fact hash truncated to 64 bits (remaining bytes zeroed)",
     [("return payload, sha256.Sum256(prefixed), nil",
       "sum := sha256.Sum256(prefixed)\n\tfor i := 8; i < len(sum); i++ {\n\t\tsum[i] = 0\n\t}\n\treturn payload, sum, nil")]),
    ("m47", "representation", FACT, "FactID.CanonicalPayload",
     "base cell identity omits the snapshot",
     [("\tcase FactBaseCell:\n\t\twriteCanonicalString(&payload, f.SourceNamespace)\n\t\twriteCanonicalString(&payload, f.Snapshot)\n",
       "\tcase FactBaseCell:\n\t\twriteCanonicalString(&payload, f.SourceNamespace)\n")]),
    # --- Grouping / NULL edge cases ------------------------------------------
    ("m49", "grouping-null", AV2, "matchingGroupRowsV2",
     "group membership uses SQL = (NULL never matches) instead of IS NOT DISTINCT FROM",
     [("equal, err := SQLValueNotDistinctV2(types[field], row.Cells[field].Value, output[field])",
       "truth, err := SQLValueEqualV2(types[field], row.Cells[field].Value, output[field])\n\t\t\tequal := truth == SQLTrue")]),
    ("m50", "grouping-null", AV2, "joinEqualityKeyV2",
     "join treats NULL = NULL as a match",
     [("\t\tif canonical == \"null\" {\n\t\t\treturn \"\", false, nil\n\t\t}\n", "")]),
    # --- Pagination -----------------------------------------------------------
    ("m51", "pagination", AV2, "PageV2",
     "LIMIT off by one (returns and charges limit+1 rows)",
     [("if limit > 0 && start+limit < end {\n\t\tend = start + limit",
       "if limit > 0 && start+limit+1 < end {\n\t\tend = start + limit + 1")]),
    ("m52", "pagination", NF, "NormalizeV2",
     "pagination omits the stable tie-break key from ORDER BY",
     [("\t\tfor _, field := range stable {\n\t\t\texpression := canonicalField(product.SourceNamespace, field)",
       "\t\tfor _, field := range stable[:0] {\n\t\t\texpression := canonicalField(product.SourceNamespace, field)")]),
]


def unified(path, before, after):
    lines = difflib.unified_diff(before.splitlines(keepends=True), after.splitlines(keepends=True),
                                 fromfile="a/" + path, tofile="b/" + path, n=3)
    return "diff --git a/%s b/%s\n" % (path, path) + "".join(lines)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--root", default=".")
    args = parser.parse_args()
    here = os.path.join(args.root, "evaluation", "mutation")
    patch_dir = os.path.join(here, "patches")
    os.makedirs(patch_dir, exist_ok=True)
    for name in os.listdir(patch_dir):
        if name.endswith(".patch"):
            os.remove(os.path.join(patch_dir, name))
    catalogue = []
    seen = set()
    for mid, category, path, function, description, edits in MUTANTS:
        if mid in seen:
            sys.exit("duplicate mutant id " + mid)
        seen.add(mid)
        with open(os.path.join(args.root, path), encoding="utf-8") as handle:
            before = handle.read()
        after = before
        for old, new in edits:
            count = after.count(old)
            if count != 1:
                sys.exit("%s: edit %r occurs %d times in %s" % (mid, old[:60], count, path))
            after = after.replace(old, new, 1)
        if after == before:
            sys.exit(mid + ": no change")
        patch = unified(path, before, after)
        name = "%s.patch" % mid
        with open(os.path.join(patch_dir, name), "w", encoding="utf-8", newline="\n") as handle:
            handle.write(patch)
        catalogue.append({
            "id": mid, "category": category, "file": path, "function": function,
            "description": description, "patch": "patches/" + name,
            "patch_sha256": hashlib.sha256(patch.encode("utf-8")).hexdigest(),
        })
    with open(os.path.join(here, "mutants.json"), "w", encoding="utf-8", newline="\n") as handle:
        json.dump({"schema": "factgate-mutation-catalogue-v1", "mutants": catalogue}, handle, indent=2)
        handle.write("\n")
    print("wrote %d mutants" % len(catalogue))


if __name__ == "__main__":
    main()
