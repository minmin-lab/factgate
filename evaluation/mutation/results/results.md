# Mutation run 2026-12-01T06:06:21Z

PostgreSQL DSN available: true. Verdicts: K=killed, T=timeout, .=passed (mutant not detected), u=unreachable (mutated package outside the suite's dependency closure), n=not run.

| mutant | category | function | rq1 | rq2 | rq3 | rq3pg | generated | campaign | unit | status | first killer / test |
|---|---|---|---|---|---|---|---|---|---|---|---|
| m01 | dep-omit | SelectV2 | K | . | . | . | K | . | K | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m02 | dep-omit | JoinOnV2 | K | . | K | . | K | . | . | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m03 | dep-omit | AggregateFromResultsV2 | K | . | . | . | . | . | K | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m04 | dep-omit | AggregateFromResultsV2 | K | . | . | . | K | . | K | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m05 | dep-omit | ObserveV2 | K | . | K | K | K | . | K | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m06 | dep-omit | ScanV2 | K | . | K | . | K | . | K | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m07 | dep-omit | unionDistinctRowDependencyV2 | K | . | . | . | . | . | K | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m08 | dep-omit | AggregateFromResultsV2 | K | . | . | . | K | . | . | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m09 | dep-omit | ordinalDeriver.acceptGrouped | u | u | u | . | u | u | K | killed_by_unit_tests_only | unit gateway.TestOrdinalDerivationGroupedExactlyRefinesV2Oracle |
| m10 | dep-omit | ordinalDeriver.acceptGrouped | u | u | u | . | u | u | K | killed_by_unit_tests_only | unit gateway.TestOrdinalDerivationGroupedExactlyRefinesV2Oracle |
| m11 | dep-omit | ordinalDeriver.acceptGrouped | u | u | u | . | u | u | K | killed_by_unit_tests_only | unit gateway.TestOrdinalDerivationGroupedExactlyRefinesV2Oracle |
| m12 | dep-omit | newOrdinalDeriver | u | u | u | . | u | u | K | killed_by_unit_tests_only | unit gateway.TestOrdinalDerivationUnionAlternativesUseMaxAndRefineV2Oracle |
| m13 | dep-omit | ordinalDeriver.commitUngrouped | u | u | u | . | u | u | K | killed_by_unit_tests_only | unit gateway.TestOrdinalDerivationScanExactlyRefinesV2Oracle |
| m14 | dep-over | ObserveV2 | K | . | . | . | . | . | K | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m15 | dep-over | PageV2 | K | . | . | . | K | . | K | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m16 | dep-over | SelectV2 | K | . | . | . | K | . | K | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m17 | result-id | FactID.CanonicalPayload | K | . | . | . | K | K | . | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m18 | result-id | FactID.CanonicalPayload | K | . | . | . | K | K | . | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m19 | result-id | FactID.CanonicalPayload | K | . | . | . | K | K | . | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m20 | result-id | FactID.CanonicalPayload | K | . | . | . | K | . | K | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m21 | result-id | UnionDistinctV2 | . | K | . | K | . | . | K | killed_by_oracle | rq2 exposure.TestMutationProbeRQ2 |
| m22 | result-id | AggregateFromResultsV2 | K | . | . | . | K | . | . | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m23 | result-id | WitnessMultiset.Merge | . | . | . | . | K | . | K | killed_by_oracle | generated  |
| m24 | outcome | ordinalDeriver.Finish | u | u | u | . | u | u | . | survived |   |
| m25 | outcome | ordinalDeriver.Finish | u | u | u | . | u | u | . | survived |   |
| m26 | outcome | atomOperatorAndValues | . | . | . | . | . | . | K | killed_by_unit_tests_only | unit queryplan.TestPredicateFootprintNOTINAndNullArePreserved |
| m27 | outcome | atomOperatorAndValues | . | . | . | . | . | . | K | killed_by_unit_tests_only | unit queryplan.TestPredicateFootprintINPackingConservationAndDuplicateIdempotence |
| m29 | outcome | settleV5ExposureMeasuredTx | u | u | u | . | u | u | . | survived |   |
| m30 | normal-form | NormalizeV2 | . | . | . | . | . | . | K | killed_by_unit_tests_only | unit queryplan.TestCompilerIdentityIsPinnedToItsSource |
| m31 | normal-form | NormalizeV2 | . | . | K | K | . | . | K | killed_by_oracle | rq3 exposure.TestMutationProbeRQ3 |
| m32 | normal-form | NormalizeV2 | . | . | . | . | . | . | K | killed_by_unit_tests_only | unit queryplan.TestCompilerIdentityIsPinnedToItsSource |
| m33 | normal-form | NormalizeV2 | . | . | . | . | . | . | K | killed_by_unit_tests_only | unit queryplan.TestNormalFormV2ErasesAliasesAndSortsRestrictedRewrites |
| m34 | normal-form | NormalizeV2 | . | . | . | . | . | . | K | killed_by_unit_tests_only | unit queryplan.TestNormalFormV2ErasesAliasesAndSortsRestrictedRewrites |
| m35 | normal-form | NormalizeV2 | . | . | K | . | . | . | K | killed_by_oracle | rq3 exposure.TestMutationProbeRQ3 |
| m36 | normal-form | NormalizeV2 | . | . | . | . | . | . | . | survived |   |
| m37 | ledger | MergeObservations | . | K | K | . | . | . | K | killed_by_oracle | rq2 exposure.TestMutationProbeRQ2 |
| m38 | ledger | exceedsOrdinalLimit | u | u | u | . | u | u | K | killed_by_unit_tests_only | unit control.TestOrdinalDynamicCollisionAndOverBudgetRollback |
| m39 | ledger | exceedsOrdinalLimit | u | u | u | . | u | u | K | killed_by_unit_tests_only | unit control.TestOrdinalThreeDimensionalBudgetBoundariesAreExactAndAtomic |
| m40 | ledger | exceedsOrdinalLimit | u | u | u | . | u | u | K | killed_by_unit_tests_only | unit control.TestOrdinalRootFamilyRandomSequencesConserveExactNovelty |
| m41 | ledger | settleV5ExposureMeasuredTx | u | u | u | . | u | u | . | survived |   |
| m42 | ledger | settleV5ExposureMeasuredTx | u | u | u | . | u | u | . | survived |   |
| m43 | ledger | settleBudgetTx | u | u | u | . | u | u | K | killed_by_unit_tests_only | unit control.TestListQueriesPageTraversesBeyondFiveHundredRecords |
| m44 | representation | BitmapSet.Difference | u | u | u | . | u | . | K | killed_by_unit_tests_only | unit ordinal.TestBitmapSetExactAlgebraIsImmutable |
| m45 | representation | BitmapSet.Union | u | u | u | . | u | . | K | killed_by_unit_tests_only | unit ordinal.TestBitmapSetExactAlgebraIsImmutable |
| m46 | representation | FactID.CanonicalPayloadHash | K | . | . | . | K | K | K | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m47 | representation | FactID.CanonicalPayload | K | . | K | . | K | . | K | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m49 | grouping-null | matchingGroupRowsV2 | K | K | . | . | K | . | K | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m50 | grouping-null | joinEqualityKeyV2 | . | . | . | . | . | . | K | killed_by_unit_tests_only | unit exposure.TestV2JoinUsesPostgreSQLNullAndTypedNumericEquality |
| m51 | pagination | PageV2 | K | . | . | . | K | . | K | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m52 | pagination | NormalizeV2 | . | . | . | . | . | . | K | killed_by_unit_tests_only | unit queryplan.TestNormalFormV2ErasesAliasesAndSortsRestrictedRewrites |

## Detection rate per suite (non-stillborn mutants)

| suite | killed | of | rate |
|---|---|---|---|
| rq1 | 20 | 50 | 40.0% |
| rq2 | 3 | 50 | 6.0% |
| rq3 | 7 | 50 | 14.0% |
| rq3pg | 3 | 50 | 6.0% |
| generated | 18 | 50 | 36.0% |
| campaign | 4 | 50 | 8.0% |
| unit | 38 | 50 | 76.0% |

## Status per category

| category | live | killed by an oracle | unit only | survived | stillborn |
|---|---|---|---|---|---|
| dep-omit | 13 | 8 | 5 | 0 | 0 |
| dep-over | 3 | 3 | 0 | 0 | 0 |
| grouping-null | 2 | 1 | 1 | 0 | 0 |
| ledger | 7 | 1 | 4 | 2 | 0 |
| normal-form | 7 | 2 | 4 | 1 | 0 |
| outcome | 5 | 0 | 2 | 3 | 0 |
| pagination | 2 | 1 | 1 | 0 | 0 |
| representation | 4 | 2 | 2 | 0 | 0 |
| result-id | 7 | 7 | 0 | 0 | 0 |
| **total** | 50 | 25 (50.0%) | 19 | 6 | 0 |
