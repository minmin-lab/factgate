# Accounting mutation campaign (E4)

Measures how many seeded accounting bugs the paper's correctness evidence
detects. Production code is never edited in place: each mutant is a frozen
patch (`patches/<id>.patch`, SHA-256 in `mutants.json`) that the driver applies
to a scratch copy of the tree, one at a time, and reverts with a byte-for-byte
check.

```sh
make eval-mutation                                   # all mutants, all suites
go run ./evaluation/cmd/mutation -only m01,m44       # a subset
go run ./evaluation/cmd/mutation -suites rq1,generated
```

Set `CONTROL_TEST_POSTGRES_DSN` and `BUSINESS_TEST_POSTGRES_DSN` (as for
`make eval-exposure`, PostgreSQL 16.14 with `db/init`) to run the
PostgreSQL-backed suites; without them those suites are `not_run` and the
PostgreSQL tests of the unit suite skip (skips are listed per suite).

Suites, in order (`evaluation/cmd/mutation/main.go`):

| id | what runs | compares against |
|---|---|---|
| rq1 | RQ1 loop of `exposureeval.Run` (24 cases) | `exposureoracle` |
| rq2 | RQ2 preflight + closed-language rewrite invariance | production self-consistency |
| rq3 | RQ3 deterministic cases + outcome probing | fixed expectations |
| rq3pg | the five RQ3 PostgreSQL integration tests of `run-exposure.sh` (no `-race`) | fixed expectations |
| generated | `generated-algebra` campaign, 5,000 plans | `generatedalgebra` reference (built on `exposureoracle`) |
| campaign | `go test ./evaluation/finalv5oracle` (no deployment) | frozen oracle expectations |
| v5settle | E4b: `TestV5RootFamilyRandomSequencesConserveExactNovelty` (V5 settlement, PostgreSQL) | plain-set model in the test |
| v5derive | E4b: `TestV5DerivationOracleGeneratedPlans` (V5 ordinal derivation) | `generatedalgebra` reference + plan-derived Outcome expectations |
| nfident | E4b: normal-form identity coverage + V5 replay-key pages | listed identity components / equivalences |
| unit | `go test` of the mutated package, E4b oracle tests excluded (`-skip`) | package tests (not an oracle) |

The RQ1–RQ3 probes live in `probes/` behind the `mutationprobe` build tag and
are copied into `evaluation/exposure` of the scratch tree only; they apply the
same acceptance conditions as `Run()` and `TestExposureEvaluationCorpus`, split
per research question. A suite whose dependency closure (`go list -test
-deps`) does not contain the mutated package is reported `unreachable` without
running. A mutant that does not compile is `stillborn` and excluded from rates.

`-merge a.json,b.json` combines result files suite by suite (later verdicts
win), which is how a corrected mutant or a new detector column is added to an
existing campaign without rerunning the unchanged columns.

`gen_patches.py` regenerates the patches from the catalogue of exact text
edits; `go test ./evaluation/mutation` checks the frozen digests, that every
patch still applies, an apply/revert round trip, and the driver's
classification on a small fixture module.
