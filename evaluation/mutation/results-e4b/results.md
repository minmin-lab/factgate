# Mutation run 2026-12-01T06:06:21Z

PostgreSQL DSN available: true. Verdicts: K=killed, T=timeout, .=passed (mutant not detected), u=unreachable (mutated package outside the suite's dependency closure), n=not run.

| mutant | category | function | rq1 | rq2 | rq3 | rq3pg | generated | campaign | v5settle | v5derive | nfident | unit | status | first killer / test |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| m01 | dep-omit | SelectV2 | K | . | . | . | K | . | . | . | . | K | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m02 | dep-omit | JoinOnV2 | K | . | K | . | K | . | . | . | . | . | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m03 | dep-omit | AggregateFromResultsV2 | K | . | . | . | . | . | . | . | . | K | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m04 | dep-omit | AggregateFromResultsV2 | K | . | . | . | K | . | . | . | . | K | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m05 | dep-omit | ObserveV2 | K | . | K | K | K | . | . | . | . | K | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m06 | dep-omit | ScanV2 | K | . | K | . | K | . | . | . | . | K | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m07 | dep-omit | unionDistinctRowDependencyV2 | K | . | . | . | . | . | . | . | . | K | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m08 | dep-omit | AggregateFromResultsV2 | K | . | . | . | K | . | . | . | . | . | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m09 | dep-omit | ordinalDeriver.acceptGrouped | u | u | u | . | u | u | u | K | . | K | killed_by_oracle | v5derive gateway.TestV5DerivationOracleGeneratedPlans |
| m10 | dep-omit | ordinalDeriver.acceptGrouped | u | u | u | . | u | u | u | K | . | K | killed_by_oracle | v5derive gateway.TestV5DerivationOracleGeneratedPlans |
| m11 | dep-omit | ordinalDeriver.acceptGrouped | u | u | u | . | u | u | u | K | . | K | killed_by_oracle | v5derive gateway.TestV5DerivationOracleGeneratedPlans |
| m12 | dep-omit | newOrdinalDeriver | u | u | u | . | u | u | u | . | . | K | killed_by_unit_tests_only | unit gateway.TestOrdinalDerivationUnionAlternativesUseMaxAndRefineV2Oracle |
| m13 | dep-omit | ordinalDeriver.commitUngrouped | u | u | u | . | u | u | u | K | . | K | killed_by_oracle | v5derive gateway.TestV5DerivationOracleGeneratedPlans |
| m14 | dep-over | ObserveV2 | K | . | . | . | . | . | . | . | . | K | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m15 | dep-over | PageV2 | K | . | . | . | K | . | . | . | . | K | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m16 | dep-over | SelectV2 | K | . | . | . | K | . | . | . | . | K | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m17 | result-id | FactID.CanonicalPayload | K | . | . | . | K | K | . | K | . | . | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m18 | result-id | FactID.CanonicalPayload | K | . | . | . | K | K | . | K | . | . | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m19 | result-id | FactID.CanonicalPayload | K | . | . | . | K | K | . | K | . | . | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m20 | result-id | FactID.CanonicalPayload | K | . | . | . | K | . | . | K | . | K | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m21 | result-id | UnionDistinctV2 | . | K | . | K | . | . | . | . | . | K | killed_by_oracle | rq2 exposure.TestMutationProbeRQ2 |
| m22 | result-id | AggregateFromResultsV2 | K | . | . | . | K | . | . | . | . | . | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m23 | result-id | WitnessMultiset.Merge | . | . | . | . | K | . | . | . | . | K | killed_by_oracle | generated  |
| m24 | outcome | ordinalDeriver.Finish | u | u | u | . | u | u | u | K | . | . | killed_by_oracle | v5derive gateway.TestV5DerivationOracleGeneratedPlans |
| m25 | outcome | ordinalDeriver.Finish | u | u | u | . | u | u | u | K | . | . | killed_by_oracle | v5derive gateway.TestV5DerivationOracleGeneratedPlans |
| m26 | outcome | atomOperatorAndValues | . | . | . | . | . | . | u | . | . | K | killed_by_unit_tests_only | unit queryplan.TestPredicateFootprintNOTINAndNullArePreserved |
| m27 | outcome | atomOperatorAndValues | . | . | . | . | . | . | u | . | . | K | killed_by_unit_tests_only | unit queryplan.TestPredicateFootprintINPackingConservationAndDuplicateIdempotence |
| m29 | outcome | settleV5ExposureMeasuredTx | u | u | u | . | u | u | K | . | . | . | killed_by_oracle | v5settle control.TestV5RootFamilyRandomSequencesConserveExactNovelty |
| m30 | normal-form | NormalizeV2 | . | . | . | . | . | . | u | . | K | K | killed_by_oracle | nfident queryplan.TestNormalFormIdentityCoverageDistinguishesEveryComponent |
| m31 | normal-form | NormalizeV2 | . | . | K | K | . | . | u | . | K | K | killed_by_oracle | rq3 exposure.TestMutationProbeRQ3 |
| m32 | normal-form | NormalizeV2 | . | . | . | . | . | . | u | . | . | K | killed_by_unit_tests_only | unit queryplan.TestCompilerIdentityIsPinnedToItsSource |
| m33 | normal-form | NormalizeV2 | . | . | . | . | . | . | u | . | K | K | killed_by_oracle | nfident queryplan.TestNormalFormIdentityCoverageDistinguishesEveryComponent |
| m34 | normal-form | NormalizeV2 | . | . | . | . | . | . | u | . | K | K | killed_by_oracle | nfident queryplan.TestNormalFormIdentityCoverageEquatesListedRewrites |
| m35 | normal-form | NormalizeV2 | . | . | K | . | . | . | u | . | K | K | killed_by_oracle | rq3 exposure.TestMutationProbeRQ3 |
| m36 | normal-form | NormalizeV2 | . | . | . | . | . | . | u | . | K | . | killed_by_oracle | nfident queryplan.TestNormalFormIdentityCoverageDistinguishesEveryComponent |
| m37 | ledger | MergeObservations | . | K | K | . | . | . | . | . | . | K | killed_by_oracle | rq2 exposure.TestMutationProbeRQ2 |
| m38 | ledger | exceedsOrdinalLimit | u | u | u | . | u | u | K | . | . | K | killed_by_oracle | v5settle control.TestV5RootFamilyRandomSequencesConserveExactNovelty |
| m39 | ledger | exceedsOrdinalLimit | u | u | u | . | u | u | K | . | . | K | killed_by_oracle | v5settle control.TestV5RootFamilyRandomSequencesConserveExactNovelty |
| m40 | ledger | exceedsOrdinalLimit | u | u | u | . | u | u | K | . | . | K | killed_by_oracle | v5settle control.TestV5RootFamilyRandomSequencesConserveExactNovelty |
| m41 | ledger | settleV5ExposureMeasuredTx | u | u | u | . | u | u | K | . | . | . | killed_by_oracle | v5settle control.TestV5RootFamilyRandomSequencesConserveExactNovelty |
| m42 | ledger | settleV5ExposureMeasuredTx | u | u | u | . | u | u | K | . | . | . | killed_by_oracle | v5settle control.TestV5RootFamilyRandomSequencesConserveExactNovelty |
| m43 | ledger | settleBudgetTx | u | u | u | . | u | u | . | . | . | K | killed_by_unit_tests_only | unit control.TestListQueriesPageTraversesBeyondFiveHundredRecords |
| m44 | representation | BitmapSet.Difference | u | u | u | . | u | . | K | . | . | K | killed_by_oracle | v5settle control.TestV5RootFamilyRandomSequencesConserveExactNovelty |
| m45 | representation | BitmapSet.Union | u | u | u | . | u | . | K | . | . | K | killed_by_oracle | v5settle control.TestV5RootFamilyRandomSequencesConserveExactNovelty |
| m46 | representation | FactID.CanonicalPayloadHash | K | . | . | . | K | K | K | K | . | K | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m47 | representation | FactID.CanonicalPayload | K | . | K | . | K | . | . | K | . | K | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m49 | grouping-null | matchingGroupRowsV2 | K | K | . | . | K | . | . | . | . | K | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m50 | grouping-null | joinEqualityKeyV2 | . | . | . | . | . | . | . | . | . | K | killed_by_unit_tests_only | unit exposure.TestV2JoinUsesPostgreSQLNullAndTypedNumericEquality |
| m51 | pagination | PageV2 | K | . | . | . | K | . | . | . | . | K | killed_by_oracle | rq1 exposure.TestMutationProbeRQ1 |
| m52 | pagination | NormalizeV2 | . | . | . | . | . | . | u | . | K | K | killed_by_oracle | nfident queryplan.TestNormalFormIdentityCoverageEquatesListedRewrites |

## Detection rate per suite (non-stillborn mutants)

| suite | killed | of | rate |
|---|---|---|---|
| rq1 | 20 | 50 | 40.0% |
| rq2 | 3 | 50 | 6.0% |
| rq3 | 7 | 50 | 14.0% |
| rq3pg | 3 | 50 | 6.0% |
| generated | 18 | 50 | 36.0% |
| campaign | 4 | 50 | 8.0% |
| v5settle | 9 | 50 | 18.0% |
| v5derive | 12 | 50 | 24.0% |
| nfident | 7 | 50 | 14.0% |
| unit | 38 | 50 | 76.0% |

## Status per category

| category | live | killed by an oracle | unit only | survived | stillborn |
|---|---|---|---|---|---|
| dep-omit | 13 | 12 | 1 | 0 | 0 |
| dep-over | 3 | 3 | 0 | 0 | 0 |
| grouping-null | 2 | 1 | 1 | 0 | 0 |
| ledger | 7 | 6 | 1 | 0 | 0 |
| normal-form | 7 | 6 | 1 | 0 | 0 |
| outcome | 5 | 3 | 2 | 0 | 0 |
| pagination | 2 | 2 | 0 | 0 | 0 |
| representation | 4 | 4 | 0 | 0 | 0 |
| result-id | 7 | 7 | 0 | 0 | 0 |
| **total** | 50 | 44 (88.0%) | 6 | 0 | 0 |
