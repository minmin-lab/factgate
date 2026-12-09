# Final-V5 contract amendment v1.14

Previous release:
final-v5-contracts-v1.13

New release:
final-v5-contracts-v1.14

## Why this release exists

Reviewers of the manuscript objected that the meaningful baselines -- the
a-priori counter budgets, the adversary tiers, throughput and the 10^7 scale
ladder -- were unsealed pilots, while the sealed v1.13 campaign
(formal-v113-publication-05) contained only the comparisons the paper itself
calls non-comparisons. The cause was structural: the publication planner
admitted only profiles of the nine protocol experiments and silently left out
every other registered profile, and the campaign totals (172 cells, 125
profile cells, 36 + 11 deployment-free cells, 33 deployments, three fresh
executions) were literals in six places. The next sealed campaign runs on a new
host with every number replaced, so the experiments behind those baselines
must enter it as sealed cells.

v1.14 therefore (1) derives the campaign shape from the protocol instead of
literals, (2) promotes already-registered pilot profiles into the protocol, and
(3) records the host and tooling changes made since v1.13 that the next sealed
campaign runs under.

## What changes

### Protocol and workload matrix

- `protocol/protocol-v1.yaml` (SHA-256 `a7cd2cd4…` → `c891004a…`):
  - `standard` (5 warmups / 30 samples / 1 process) adds `scale7`;
  - `security` (0 / 3 / 1, deterministic traces) adds `counter`, `adversary`
    and `compare7`;
  - new contract `throughput` (1 warmup / 10 samples / 1 process; one sample is
    one concurrent round);
  - `campaign_finalizer_requires_experiments` adds `scale7`, `compare7`,
    `counter`, `adversary`, `throughput`.
- `protocol/workloads-v1.yaml` (SHA-256 `b698b036…` → `07b23d2b…`) adds five
  profiles; the nine v1.13 profiles are byte-identical:

  | Experiment | Workload | Scales x modes | Cells | Carrier profile(s) |
  |---|---|---|---|---|
  | `scale7` (E7) | `scale7-ladder-v1` | `sum-ladder` x direct, novel, replay | 3 | `scale7` |
  | `compare7` | `compare7-sequence-v1` | `seq-60` x bdg | 1 | `scale7` (same closure) |
  | `counter` (E2, paper name "baseline arms") | `counter-comparator-v1` | natural, shuffled-v1, novelty-first-v1 x exact, rows, queries | 9 | `counter-exact`, `counter-rows`, `counter-queries` |
  | `adversary` (E6 controls) | `adversary-extraction-v1` | bisection, greedy x owner, tightened, loosened | 6 | `adversary-owner`, `adversary-tightened`, `adversary-loosened` |
  | `throughput` (E3) | `ample-budget-throughput-v1` | k1-n10 … k4-n50 (8) x disjoint, identical, disjoint_retry3 | 24 | `benign-x4` |

  The experiment ID stays `counter`: it is the adapter dispatch key, the
  sample `experiment_id` and the key of the retained pilot evidence
  (`pilot-counter-rigor-03`); renaming it would orphan that evidence. The
  paper may call the experiment "baseline arms".

- `config/profiles/workloads-v1.yaml` declares the `throughput` cells on the
  exact benign-x4 Product set, so they resolve to the existing benign-x4
  profile (same closure digest) instead of a new profile.

### Profiles that stay pilot-only

`counter-release`, `benign-recipe`, `benign-x2`, `footprint-bounded` and
`footprint-unlimited` remain registered and pilot-runnable; the protocol does
not admit their cells, so the publication plan does not deploy them. The benign
x4 trace cell stays pilot-only too; benign-x4 deploys in a publication campaign
for its throughput cells only (the shape records it as `pilot_only_cells: 1`).
An experiment is never split across the protocol boundary on one profile.

### Derived campaign shape

`finalv5profile.LoadPublicationInputs` derives the publication shape from the
protocol, the workload manifest, the Contract Index release, the profile
registry and the RQ5 coordinate map. The planner, the zero-deployment dry
gate, the split finalizer, the launcher (`run-profile-campaign.sh`), the
non-profile smoke, the seal script and the paper pipeline read it (Go directly;
shell via `final-v5-campaign-plan -shape` or the validated plan; Python via the
committed, generated `profiles/publication-campaign-shape-v1.json`, verified by
`final-v5-campaign-plan -verify-shape` in `validate.sh`). Publication configs
take warmups, samples, processes and fresh deployments from the protocol
(`Config.Validate`), not from a per-experiment copy. For the v1.13 inputs the
derivation reproduces every former literal (172 / 125 / 36 / 11 / 11
deployments / 33 records / 3 fresh executions / 9,393 + 19,740 samples;
`evaluation/internal/finalv5profile/testdata/publication-shape-v113`).

v1.14 shape as first released: 19 profile deployments x 3 = 57 deployment
records, 168 profile cells + 47 deployment-free cells (scale-outcome-merkle 36,
compiler 11) = 215 cells, 6 deployment-free executions, 10,527 profile + 19,740
deployment-free = 30,267 measured samples. The C2 extension below changes it to
the shape the committed `profiles/publication-campaign-shape-v1.json` records.

### Publication-class execution of the promoted experiments

- `scale7`, `compare7`, `counter`, `adversary`: their adapters, validators and
  profile-campaign terminal shapes are class-independent; promotion needs only
  the protocol entry and a protocol-bound config
  (`config/<experiment>.publication.json`; the pilot `*.example.json` keep the
  pilot cell sets, e.g. counter's release arm). The adapter advertises their
  capability from the embedded protocol and the real cell predicates.
  Not yet observed: a publication-class run with 3 (security) or 35
  (scale7) samples per cell in one deployment; every pilot so far took one.
- `throughput`: a sample-producing adapter (`final-v5-adapter/throughput.go`,
  evidence `taskgate-final-v5-throughput-evidence-v1`, validator
  `experiment.ValidateThroughputEvidence`, runner `v5-throughput`) seals the
  P10.B6 pilot's questions with its definitions: novel = a settled request
  that charged any fact; settled/s and novel/s = count over the round's drain;
  CONFLICT = a request whose final attempt returned the public `CONFLICT` code
  (the Outcome-set CAS giving up at `ordinalCASMaxAttempts`). Semantics fixed
  for the sealed experiment:
  - one sample is one round; every round provisions fresh roots (K roots x N
    contenders on the benign-x4 route), so no round inherits a head, ledger or
    budget (the pilot ran two rounds on the same roots);
  - all K*N calls are released together by a start barrier; the drain runs from
    the release to the last return;
  - disjoint: contender i reads `row_id = base+i`; identical: every contender
    reads `row_id = base+1`; `base = 100 x order_position`, so no two rounds of
    a deployment send the same statement; the nested overlap of the pilot is
    not in v1.14;
  - `disjoint_retry3` resubmits a CONFLICT under a fresh request_id up to three
    times after a 50-150 ms jittered pause seeded from the operation (P10-R2.C4b).
    The mode replaces the `identical_retry3` first proposed for v1.14: in the
    retained pilots no identical request ever ended CONFLICT (P10.B6 and the
    C4b control pass), while disjoint ones did at one root x 50 (39 of 300 in
    B6, 38 of 300 in the C4b control pass), so a retry control is informative only on disjoint;
  - any refusal other than CONFLICT, or a call that does not complete, fails
    the sample (no silent skip); the retained raw sample keeps every request;
  - p50/p95 are Type-7 quantiles over the pooled requests of a cell's measured
    rounds (the pilot reported the median over rounds of per-round quantiles).
  Every round asserts: exactly K*N requests, each (root, contender) once;
  CONFLICTs uncharged and only after the permitted resubmissions; settled
  requests return their one row; disjoint rows are all novel and charge the
  same facts; identical rounds have exactly one novel settlement per root;
  each fresh root starts empty, its ledger moves by exactly the summed charges
  of its settled requests, and its head epoch advances once per novel
  settlement, each novel settlement reporting a distinct epoch in that
  interval; the drain covers every request; the summary equals its
  recomputation. These invariants hold on all 36 retained first rounds of the
  P10.B6 and C4b pilots (`TestThroughputInvariantsHoldOnRetainedPilotRounds`).
  The launcher still refuses, before the Gateway build, a campaign whose
  experiments lack a config source or (publication) a complete capability.

### Host and tooling changes since v1.13 recorded by this release

- Result object store built from source (`a664d48b`,
  `docs/object-store-from-source.md`): `taskgate-object-store:RELEASE.2025-04-22T22-12-26Z`
  and `taskgate-object-store-mc:RELEASE.2025-04-16T18-13-26Z` from
  `Dockerfile.objectstore` (`make object-store-images`), because upstream
  withdrew the pinned images. Same releases as v113-05; base images and Go
  toolchain differ and are disclosed; the environment manifest of the next
  sealed campaign records the two local image IDs.
- New host class: evo-x3, WSL2 Ubuntu-22.04 (32 threads, 94 GiB, ext4 VHD).
  Publication preflight stays WSL2-only. The campaign scripts derive the
  repository root instead of the v1.13 host path (`ce8eab70`). Whether the
  v1.11 attestation-footprint qualification inputs from the old host are
  re-qualified on this host is an open author decision.
- Conditional scale-e7 compilation (`ffaead08`, `16bf7b80`): only a deployment
  whose profile closure contains `final-v5-scale-e7-v1` (the scale7 profile)
  compiles that index and installs eight publications; every other deployment
  uses `snapshot-sidecar-install-no-scale-e7` (seven publications). The data
  and artifacts a profile reads are byte-identical; disclosed as "each
  deployment compiles only the snapshot indexes its profile closure needs".
- The runner removes each deployment's full snapshot-artifact dump after the
  deployment record is written (`744e4ef7`); the record never referenced it.
- Configurable evidence mirror `TASKGATE_EVIDENCE_MIRROR` (`c023a894`): a
  durability copy outside the evidence chain; sealing reads only local `raw/`.
- Declared grain (`cd636dcb`, `5dcd452b`, `46efdc04`): a Product may declare
  `entity_key_granularity: block`; Dependency is then accounted per block.
  Fail-closed rules: row-returning queries, joins and unions over a block
  Product are refused; a block Product is refused anywhere but the
  single-product V5 ordinal path (`ErrBlockProductOutsideOrdinalV5`) and by
  Catalog validation unless the deployment's ordinal route profile is V5; the
  per-block companion is left-joined so a provenance row whose key the
  publication does not hold (NULL key component, key outside the snapshot) is
  refused instead of silently shrinking the footprint. Row-grain Products
  compile to the same statements and digests as before. No v1.14 protocol
  Product is block-grain.
- Experiment-only size-cap switch (`da0c7a32`):
  `TASKGATE_EXPERIMENT_LIFT_SIZE_CAPS=<experiment>` lifts the 1 GiB
  dictionary, 16 GiB bundle and 2 GiB Gateway HOT ceilings for snapshot-index,
  sidecar-install and the Gateway; refused unless the class is pilot, or
  publication with the experiment in `capLiftPublicationExperiments` (empty);
  a lifted run is marked in the activation diagnostic. As first released no
  v1.14 experiment could use it in a publication campaign; the C2 extension
  below adds exactly `grain` to the allow-list.

## C2 extension: the new experiments of the next sealed campaign

Work package C2 extends this release (same release ID, digests re-pinned) with
the experiments the reviewers asked to see sealed. Protocol SHA-256
`c891004a…` → `9c23a160…`, workload manifest `07b23d2b…` → `e41a77ee…`
(every descriptor, config, verifier constant and doc pinned to file bytes; the
registry, coverage, intersection and shape regenerated by `final-v5-profile`
and `final-v5-campaign-plan -write-shape`).

### E6: adversary-drain and the live informed adversary

- New profile `adversary-drain`: the adversary-owner closure with the
  never-queried decoys `provsql_orders` + `provsql_nonce` and the profile-only
  route to `final-v5-adversary-drain-v1` (B_R 10, B_D 12, B_O 12, B_Q 24, rows
  500: the owner tier with B_D cut to the secret-independent evidence). It was
  registered through the generator path (workload declaration, closure alias,
  projection, profile-only route, regeneration to a fixed point); the former
  hand-written `evaluation/finalv5adversary/testdata/adversary-drain.catalog.yaml`
  is gone. Its schema attestation was computed by `final-v5-profile-attest`
  against a disposable PostgreSQL 16 initialized from `db/init` (the same
  run reproduced all 24 committed attestations byte for byte).
- New cells `adversary/adversary-informed-v1/{k1,k2}/{owner-wide,tightened,drain,tightq}`
  (8; owner-wide and tightened on their existing profiles, drain and tightq on
  their own; owner-wide and tightq are introduced by the C3 extension below). The
  loosened tier has no informed cell: the simulator's informed strategy
  chooses the plain channel there (plain bisection already recovers 11 bits).
- The strategy's decisions are separated from the ledger that answers them
  (`finalv5adversary.RunInformed` over an `InformedExecutor`); the simulator
  answers from the structural ledger, the adapter
  (`final-v5-adapter/adversary_informed.go`) from the real Gateway. One sample:
  a task tree of k tasks (root + delegated children), the plan's
  secret-independent fillers on the root, then threshold probes children first
  and the root last (a child may query only while the root is ACTIVE; the root
  archives at its own last charged attempt), every threshold chosen from the
  returned outcome class, released count and `get_budget` used/limit; then a
  separate fresh root runs the fixed assumption checks (`count(*)`, a two-row
  receipt-prefix count). The task approves `department` besides `receipt_no`
  and `amount` (the owner tier's Release channel pages department cells).
- Evidence `taskgate-final-v5-informed-adversary-evidence-v1`: per attempt the
  statement digest, outcome class and code, root-ledger snapshots and charges,
  latency, the counters read before every decision, the recovered interval and
  bits, the simulator's predicted run for the cell with the first divergence,
  and A1–A8 of review-2026-12/e6-informed-adversary.md judged from the observed
  run (`finalv5adversary.JudgeAssumptions`: confirmed / refuted /
  not_exercised). `ValidateInformedAdversaryEvidence` replays the recorded
  answers through `RunInformed` (the adapter must have followed the strategy),
  recomputes every derived field, the prediction and the verdicts, and requires
  uncharged refusals. It does not require the run to match the prediction: a
  refuted assumption is a sealed result; a transport, provisioning or
  result-verification failure fails the sample.
- The frozen bisection/greedy cells, `corpus-v1.json` and the pinned E6 grid
  are unchanged.

### E2: legitimate-task workload

- New cells `counter/counter-legit-tasks-v1/legit-12/{exact,rows,queries}` on
  the three counter arm profiles: twelve benign statements serving the granted
  purpose (three receipt pages, counts and listings of large receipts, the
  whole list), on their own fresh root under each arm. The a-priori table
  (`finalv5counter/legit-v1.json`, generated by
  `counter-comparator-corpus`, the comparator corpus bytes unchanged) admits
  12/12 under the row and query counters and 5/12 under the exact arm, whose
  Dependency floor the three pages already fill. The counter adapter and
  `ValidateCounterEvidence` run and pin it like the comparator trace.
  Neither `evaluation/finalv5benign` (a different relation) nor
  `budget-utility-sweep` (arithmetic, not measured) could be reused.
- The accounting-off arm is not a sealed arm (author decision 2026-12-01; see
  C3 below). For the record, B5 arm (i) used three
  things together: an exposure-free twin Catalog (`b5-catalogs`: no snapshot
  publications, no fact limits), the overlay `compose.b5-no-exposure.yaml`
  (`GATEWAY_SNAPSHOT_ARTIFACT_DIR: ""`) and a forged one-profile registry
  (`run-b5-ablation.sh`). The environment override alone (the campaign design's
  plan) cannot work: Catalog validation refuses resource-only routes in any
  Catalog with snapshot publications, and Control's V4 cutover triggers refuse
  non-V4/V5 grants after activation; `deployment-overrides-v1.json` is also
  closed to integer values of the concurrency profile. A sealed accounting-off
  arm would need a non-ordinal deployment kind in the profile machinery, which
  the author declined.

### E2: naive exact ledger, ledger level (experiment `naiveledger`)

Author decision: ledger-level pairing only. A deployment-free experiment of
its own (contract `ledgerpair` since C3: 2 warmups / 10 samples) rather than a cell family
of `scale`: the scale contract descriptor (`contracts/scale-v1.json`) and its
verifier enumerate every scale cell with a hand-reviewed design, so the
separate experiment is the smaller change. Cells
`naiveledger/naive-ledger-pair/{1e4,1e5,1e6}/paired`. One sample settles the
same deterministic Outcome-hash footprint through the production V5
Outcome-set ledger (`control.EvaluateOutcomeRadixPostgresV5`: radix
difference/union and persistence) and the naive per-fact-row ledger
(`evaluation/internal/naiveledger`) in one fresh Control PostgreSQL: a history
of N facts, a candidate of N facts half in the history (budget 1.5N:
admitted), one fresh probe (refused). It records each ledger's candidate
settlement latency, stored rows/objects and bytes, novelty, decisions and the
settled union; `ValidateNaiveLedgerPair` requires both ledgers to reproduce the
fixture's novelty and decisions and the same union. The production decision is
the production rule (`exceedsOrdinalLimit`) applied to the production novelty;
the production store is content addressed and shared across roots, so its
size is the store after the sample, the naive size is the root's own rows.

### E1: deployment-free segment `grain`

- Protocol profile `grain` (contract `grain`: 0 warmups / 1 sample / 1 process,
  three fresh executions): `grain-block-v1` {m1, m4, m12, m23}-narrow and
  m1-wide; `grain-row-v1` m1-narrow; `grain-row-capped-v1` {m4-narrow,
  m1-wide} x {default, lifted} (10 cells). One sample is one
  `final-v5-grain` arm in its own disposable environment; the replay
  distribution (5 warmups + 30 samples per query) is inside the arm record.
- Pinned outcomes (`experiment.GrainCell`, from the retained pilot): every
  block arm and row m1-narrow pass under the default caps; row m4-narrow and
  row m1-wide end `refused_by_size_cap` at compile under the default caps (a
  recorded outcome, the sample passes) and pass with the caps lifted.
- Row grain at 12 and 23 months is not a sealed cell; it stays the retained
  pilot. With the caps lifted both ended in an out-of-memory kill of the
  snapshot compiler (79.85 GiB of an 80 GiB cgroup on a 94 GiB host) after
  ~13 minutes each: the failure point is host memory, not a cap or a design
  property, re-recording it three times costs ~80 minutes, and an OOM kill on
  the campaign host risks the host itself.
- `grain` is the only entry of `capLiftPublicationExperiments`
  (`internal/snapshotbundle/experiment_caps.go`, the one production-code line of
  this extension, with its test). `final-v5-grain -class publication` runs
  every process under `TASKGATE_EXPERIMENT_CLASS=publication`; the evidence
  (`taskgate-final-v5-grain-evidence-v1`) carries the arm record and its
  digest, and `ValidateGrainEvidence` requires `size_caps_lifted` to be true in
  the cell, the record, the evidence and the Gateway activation diagnostic for
  exactly the two `lifted` cells and false everywhere else.
- The launcher builds `final-v5-grain` and the four production binaries from
  the frozen checkout for each execution (backend `grain-host`).

### E4: deployment-free segment `mutation`

- Protocol profile `mutation` (contract `mutation`: 0 / 1 / 1 with
  `fresh_executions: 1`), one cell
  `mutation/mutation-catalogue-v1/catalogue-v1/all-suites`: the frozen
  catalogue (`evaluation/mutation/mutants.json`, patches pinned by SHA-256)
  against every detector suite, once. Evidence
  `taskgate-final-v5-mutation-evidence-v1` carries the driver's report and a
  per-mutant table (status, first killer, suites that detected it);
  `ValidateMutationEvidence` requires PostgreSQL DSNs (no skipped suite), a
  passing unmutated control, verified apply/revert of every built mutant and a
  table equal to its derivation from the report. A surviving mutant is a
  result.
- It runs inside the campaign as its last deployment-free segment, once: it
  is deterministic and untimed, and the split record v2 already carries
  per-segment fresh executions, so no new finalizer path is needed. Sealing it
  separately before the campaign would need the split finalizer, the seal
  script and the paper pipeline to accept an externally sealed segment
  (evidence digest, identical submission commit, its own manifest) - not
  implemented.
- Per-contract `fresh_executions` (new, optional, deployment-free contracts
  only) is read by the shape, `Config.Validate`, the split finalizer, the
  launcher and the paper pipeline; the shape records it per segment only when
  it differs from the campaign's (so the v1.13 shape fixture is unchanged).

### Launcher and finalizer generalization

`finalv5profile.DeploymentFreeSegmentsOf` is the single declaration of
deployment-free segments; `validateNonProfileSelection` accepts exactly one
declared segment's cells, and the launcher resolves each segment through one
table (`nonprofile_segment_spec`: config, backend `control` /
`compiler-fixture` / `grain-host` / `mutation-dsn`, binding). The
deployment-free pilot (`run-nonprofile-smoke.sh`) carries the same rows (a test
keeps the two tables identical) and runs each segment's own fresh executions;
a `nonprofile_smoke` config may name any declared deployment-free profile.

### Extended shape

20 profile deployments x 3 = 60 deployment records; 177 profile cells + 61
deployment-free cells (scale-outcome-merkle 36, compiler 11, grain 10,
naiveledger 3, mutation 1) = 238 cells; 13 deployment-free executions
(3 + 3 + 3 + 3 + 1); 10,608 profile + 20,041 deployment-free = 30,649 measured
samples.

## C3 extension

Work package C3 extends the release again (same release ID; protocol
`9c23a160…` → `dafa824d…`, workload manifest `e41a77ee…` → `e4bde3dd…`;
descriptors, configs, verifier constant and docs re-pinned to file bytes;
registry, coverage, intersection and shape regenerated).

### Author decisions recorded

- The informed owner cells keep the wider grant (department approved) and are
  named `owner-wide`; their evidence carries `approved_columns`. Under the
  frozen owner grant the informed attack is much weaker (simulated); the paper
  states both.
- Accounting off: no sealed arm. The accounting-off number comes from the
  retained B5 ablation pilot (arm i, `evaluation/b5-ablation`,
  `run-b5-ablation.sh`), rerun on this host later with the existing tooling and
  labelled pilot. The sealed comparison is the three counter arms, FactGate,
  and the naive ledger at ledger level.
- Row grain at 12 and 23 months stays outside the sealed `grain` segment;
  `mutation` runs inside the campaign, once.
- The `adversary-drain` (and `adversary-tightq`) schema attestations are
  recomputed from the real bootstrap during the final activation fixed point.
- **Warmups, failed samples and the deployment-free re-run (rule C), decided
  by the author in person on 2026-12-02.** It replaces the earlier rule that a
  failed warmup counts as a failed sample of its cell, fails its group and
  makes the publication launcher refuse the split.
  1. Warmups are recorded and counted, never judged as measurements. Every
     warmup outcome stays in the raw JSONL (`warmup: true`). Each cell's
     summary reports `warmup_total`, `warmup_failed` and, per failed warmup,
     its sample id, status and error code (`warmup_failures`). A failed warmup
     does not by itself fail a cell whose pre-registered measured samples are
     all present and pass. The runner returns success for an execution whose
     only failures are warmups (generalising P73); the launchers record it as
     `pass_with_warmup_failures`, the launcher gate of a profile deployment
     as status `pass_with_warmup_failures` with the failed warmups named.
  2. Measured samples are judged as before: a failed or invalid measured
     sample is retained and counted (the cell's `failed` / `invalid`), the
     cell fails ("one or more measured samples failed") and so does its group.
     The launchers record such an execution as `fail` where it is known.
  3. Nothing is re-run inside an execution, dropped or overwritten; no sample
     is retried.
  4. If, after every planned profile deployment (63) has completed and
     passed, a deployment-free group fails, the deployment-free half -- all
     six segments as a whole, never a segment or cell chosen after seeing
     results -- may be re-run once with
     `scripts/rerun-deployment-free-half.sh`, following the P9H-03 /
     formal-v113-publication-05 precedent (profile deployments kept,
     deployment-free segments re-run, then sealed and registered). The script
     checks the same sealed tree (HEAD = the records' commit, clean, published
     branch), the same plan (re-derived byte-identically), binding (file
     digest of the formal build, still valid), sealed adapter and backend
     image, and that the profile half passes the split's own validation. It
     moves the failed half unchanged to `deployment-free-attempts/attempt-1`
     with a digest manifest, writes `deployment-free-rerun.json`
     (`rerun_id`, `of`, `reason`, `kept_profile_deployments`,
     `kept_record_sha256`, attempt manifest digest) and runs the launcher's
     own deployment-free section. The split refuses a re-run record that does
     not match the campaign, its plan and kept records or whose retained
     attempt changed, and records it as `deployment_free_rerun` in the sealed
     manifest; the seal script and the publication pointer report it. At most
     one re-run: a second failure ends the campaign and a new campaign id is
     needed. The paper's protocol description states that a re-run occurred
     if it did.
  5. Profile deployments: point 1 applies (a failed warmup is recorded,
     counted and named in the launcher gate and does not stop the launcher);
     a failed measured sample or any other failure inside a profile deployment
     still stops the campaign. Profile deployments are never re-run.

### E2 naive ledger: the Release/Dependency bitmap side

The paper's scale claim concerns the Release/Dependency bitmap ledger, so the
`naiveledger` experiment adds `naive-ledger-bitmap-v1`,
`{1e4,1e5,1e6}-{o0,o100}/paired` (6 cells; the 3 Outcome-radix cells stay).
`evaluation/internal/ledgerpair` compiles a real ordinal snapshot dictionary of
2N+1 rows, publishes it (`PutOrdinalSnapshotPublication`), and settles a
history of N rows (Release = their cells, Dependency = their row facts), a
candidate of N rows at 0 or 100 percent overlap (limit exactly history +
novelty: admitted) and one fresh probe (refused) through
`Store.FinalizeOrdinalQueryMeasuredWithReceipt`, the Gateway's Control entry
point (`settleV5ExposureMeasuredTx`), and the same facts through the naive
ledger. Pass: both arms reproduce novelty and decisions, the production head's
stored set digests equal the model unions' digests, and the naive sets read
back have the same union digests. Contract `ledgerpair` (2 / 10 / 1): inputs
are deterministic and a 10^6 bitmap sample takes about a minute on the naive
side. Single-sample measurement on a disposable PostgreSQL 16 (not evidence;
production / naive candidate settlement, ms): 10^4 36 / 150 (0%), 36 / 61
(100%); 10^5 70 / 1,848, 76 / 935; 10^6 372 / 28,392, 394 / 11,904 - ratios
76x / 30x at 10^6, 26x / 12x at 10^5, 4.1x / 1.7x at 10^4. The retained pilot
(`naive-scale-replay.json`) reported 75x / 38x, 14x / 6.5x, 2.0x / 0.7x: it
paired the naive ledger with the sealed campaign's V5 settlement times on
Dependency-only candidates (Release one fact), while this pair charges N
Release and N Dependency facts per candidate (the naive ledger inserts 2N
rows instead of N) and times the whole Control finalize transaction
in-process instead of the sealed samples' settlement component.

### E5: deployment-free segment `martload`

Protocol profile `martload` (contract `martload`: 0 / 1 / 1,
`fresh_executions: 1` - deterministic): `mart-admission-v1`
{block-m23, row-m1}/admission and `mart-budget-v1` block-m23/{dependency,
outcome, release} (5 cells), each one run of `final-v5-martload` in its own
`wpe5-*` environment. Admission: all 47 application statements admitted, each
result equal to direct SQL and each Dependency charge equal to the independent
count; the 5 negative controls pinned. Budget grids pinned (Dependency
fractions 0.01, 0.02, 0.05, 0.1, 0.2, 0.4, 0.7, 1; Outcome 2..256; Release
1000, 2000, 3000, 3704, 4000, 5000, 8000, 16000, 34500), each point recording
legitimate tasks completed out of 11 and each sweep's coverage at its first
refusal; pass criteria are the tool's three consistency checks (charges vs
independent SQL count, model vs Gateway admission in the Dependency regime,
ledger unchanged on refusal), complete grids and no unsettled answer. Built
in from the pilot: the settlement timeout is fixed at 120 s (the validator
refuses a record under one minute), and only a COMPLETED answer with a result
id counts as admitted.

### Deployment-free segments: the fresh-root rule, and no lost measurement

The 2026-12-02 martload rehearsal (pilot, through `v5-martload` exactly as
`run-nonprofile-smoke.sh` invokes it) ran all five cells to a passing adapter
verdict, and the runner rejected all five: `fresh TaskGate operation lacks a
salted root task SHA-256`. The launchers set `fresh_root_per_sample: true` for
every segment, and the runner requires a pass `taskgate` sample of a fresh-root
operation to carry one salted root hash, never reused. The adapter of a
tool-run segment has no single root to name, and its sample's payload was lost
because the adapter discarded the tool's scratch directory. The same rule
rejects `grain`, `mutation` and `naiveledger` samples (none sets a root
hash); `compiler` and the Outcome-Merkle cells are exempt by mode.

Decision (no protocol, workload-manifest, config, contract-index or registry
bytes change; the activation committed at `9ef54fb0` stays valid):

- The runner exempts the experiments whose sample is not one TaskGate root
  from the per-sample fresh-root rule (`toolManagedRoots`: `grain` and
  `martload`, whose tool opens its own fresh tasks through
  `request_data_task` and the OA in an environment it creates and removes;
  `mutation` and `naiveledger`, which open no TaskGate task). The flag
  `fresh_root_per_sample` stays `true`: the config validators and both
  launchers require it, and every task these tools open is still fresh. No
  root hash is fabricated. Every other experiment keeps the rule.
- `MartloadEvidence` and `GrainEvidence` state what the sample is instead:
  `root_model: tool_managed_fresh_tasks` and `tasks_opened`, the number of
  tasks the record says the run opened (martload: the admission task, or one
  per legitimate task and sweep at every budget point; grain: one when the arm
  reached its workload). The validators recompute the count from the record.
- Tool-run adapters (`grain`, `martload`, `mutation`) copy the tool's record
  and log into `TASKGATE_FINAL_V5_TOOL_RETAIN_DIR` (both launchers set it to
  `<segment>/tool-retained`) before their scratch directory is removed, on
  every return path and before any validation. The runner writes every sample
  its validation rejects, with the whole payload and the reason, to
  `<output>.rejected` next to the execution JSONL (not `*.jsonl`, so the
  finalizers still read only samples).
- `evaluation/cmd/final-v5-adapter/segment_runner_contract_test.go` drives
  the real `martload`, `grain` and `mutation` adapter code paths (tool replaced
  by a stub writing a schema-valid record; the mutation driver by the
  committed campaign report) through the runner's own sample validation
  (`experiment.ValidateSegmentSamples`) with each segment's launcher-overridden
  publication config. Without the exemption it reproduces the rehearsal's
  five rejections.
- The same test with a disposable PostgreSQL (`TASKGATE_FINAL_V5_CONTROL_DSN`
  initialized by `final-v5-control-init`, `TASKGATE_FINAL_V5_COMPILER_DSN`
  loaded with `db/init/08-final-v5-compiler-fixture.sql`; skipped without
  them) drives the real `naiveledger` and `compiler` adapters. It found a
  second rejection: naive-ledger samples set `pipeline_ms.control_settlement`
  but left `server_total` at zero, which the runner refuses for a pass sample;
  `server_total` is now the production candidate settlement, the whole
  server-side operation of a pair. The Outcome-Merkle cells (`scale`,
  `merkle_control`) are driven too (four 10k-root cells: full, partial and
  zero block reuse) against a `final-v5-control-init` database; they pass and
  keep their fresh-root exemption by mode, and removing that exemption makes
  the test fail. Their only read of the private dataset binding is the
  `enable_outcome_merkle` gate: the real binding is loaded when
  `TASKGATE_DATASET_BINDINGS` and its two SHA pins are set, otherwise the test
  substitutes a fixture section holding only that gate (through
  `outcomeMerkleBinding`, which a static test keeps equal to
  `loadAdapterDeploymentBinding` in every non-test file).

### Deployment-free pilot: the binding gates only the segment that reads it

`run-nonprofile-smoke.sh` required the private dataset binding, pinned to
the P64b bytes `3ae86ce4…`, before any segment ran. Those bytes were lost
with the old host on 2026-09-19. The successor the author approved in
signing session #3 (`685a0e20…`) has also stopped validating, because K1.5
added an `eligibility` block to `config/catalog.yaml`, so the master Catalog
digest moved from `9c0fbe0e…` to `3543c219…`. Only `scale-outcome-merkle`
reads the binding (see the static consumer audit). The other five segments
(`compiler`, `grain`, `martload`, `mutation`, `naiveledger`; 36 of the 72
cells) were blocked by a gate they never use.

The binding is now a precondition only when a selected segment has binding
kind `binding` in the shared segment table. `TASKGATE_NONPROFILE_SEGMENTS`
(comma-separated segment IDs of the plan) runs a subset. The smoke record
names the subset (`segments_selected`) and sets
`deployment_free_closure` to `partial`, so it does not claim the whole
deployment-free closure. When the Outcome-Merkle segment is selected,
nothing changes: the same pinned file and section digests, the same strict
validator report, the same consumed record. The publication launcher
(`run-profile-campaign.sh`) is unchanged; a sealed campaign still needs a
binding that validates against the current master Catalog.

### Deployment-free segments: a recorded failure does not end the campaign

The deployment-free rehearsal `np-reh-01` (2026-12-02) stopped after 1 h 53 min.
One warmup of `naive-ledger-pair/1e6` in naiveledger execution 3 failed. The
runner retained it and all 90 measured samples of that execution, but it
exited 1 like a harness error, and the launcher (`set -e`) aborted. The four
remaining segments never ran. In the publication launcher these segments run
after every profile deployment, so the same failure would have ended a sealed
campaign of about 44 hours with no campaign record. The fail-stop precedent
would then have repeated the whole campaign.

The protocol keeps failed and invalid samples and counts them separately
(`statistics-v1.yaml`). How a failed warmup and a failed group are treated is
the author decision of 2026-12-02 recorded below (rule C); in short:
- The runner exits 3 when its closed output holds an outcome for every
  operation and some measured sample was rejected. Warmups never make it exit
  non-zero. Any other non-zero status is a harness error and still stops the
  launcher.
- The launchers record an execution as `fail` when the runner exits 3 or a
  measured sample in its JSONL did not pass, as `pass_with_warmup_failures`
  when its only failures are warmups, and as `pass` otherwise. Nothing is
  retried; the remaining executions and segments still run.
- A failed execution makes the smoke report `fail` and the publication
  launcher refuse the split; every record stays on disk. The deployment-free
  half may then be re-run once, as a whole (rule C, point 4).

The adapter's stderr of each deployment-free execution goes to a private
file under `$HOME/.taskgate-private-diagnostics/<campaign>/<segment>/`,
outside the campaign tree and its mirror. The evidence secret boundary
suppressed the cause of the np-reh-01 failure, and it could not be recovered.

The smoke now removes each segment PostgreSQL with its volume; np-reh-01
leaked one 28 GB anonymous volume per naiveledger execution.

### Grouped count(*) witness

Production V5 is normative: the witness of a grouped `count(*)` cell is the
member rows' own witness; the group-key cell enters Dependency through the
rows' support but not that witness. The independent reference
(`generatedalgebra/reference.go`) follows it and the V5 derivation oracle
test compares strictly (its relaxation switch is removed). The retired V2
algebra differs on that identity. The generated-plan campaign checks V2
strictly against its own documented definition (the V5 reference with the
key cell folded in, `EvaluateV2CountStarWitness`) and separately counts where
the two definitions differ (`count_star_witness_plans` / `_facts`), failing if
they ever differ elsewhere: on the cited seed 0 mismatches, and the
definitions differ in 365 of 5,000 plans (of 1,657 grouped plans) by 1,421
grouped `count(*)` Release facts of 55,801 compared, Dependency identical
(`generatedalgebra/results-v5-count-star-witness.json`; the cited
`results.json` was produced with the V2-imitating reference). The E4b
mutation columns of the two affected suites (generated, v5derive) were rerun
on all 50 mutants: every verdict equals the retained E4b report (m08's
generated verdict re-checked on the final reference: still killed).

### E6: tightq

`adversary-tightq`: the drain tier with B_Q = S + 2 = 6, S = 4 being the
settlements the informed strategy itself needs on drain (one filler, three
settled probes; pinned for k = 1 and 2). It demonstrates the calibration rule
the paper states instead of a mitigation: recovery is at most the summed
request budget in bits. Simulated: k1 6.00 bits (the strategy picks the plain
channel), k2 10.00 of at most 12 (dependency channel), against drain's exact
11. The simulator's grid report shows next to each cell the bound
log2 sum_{j<=S} C(Q, j), Q = k x B_Q, S = floor(B_O/2).

### Shape after C3

21 profile deployments x 3 = 63 deployment records; 179 profile cells + 72
deployment-free cells (scale-outcome-merkle 36, compiler 11, grain 10,
naiveledger 9, martload 5, mutation 1) = 251 cells; 14 deployment-free
executions (3 + 3 + 3 + 3 + 1 + 1); 10,626 profile + 20,046 deployment-free =
30,672 measured samples.

## C4 extension: E6 after the first live pilot

The first live E6 pilot (pilot-e6-informed-03/-04, review-2026-12/e6-live-results.md)
matched the simulation attempt by attempt on drain, tightened and tightq, and
found one error in the model. C4 corrects it (same release ID; workload
manifest `e4bde3dd…` → `8c053867…`; protocol unchanged; registry, coverage,
intersection and shape regenerated; the three contracts that pin the manifest
and the Contract Index re-pinned).

- Owner-wide department page. `SELECT department … ORDER BY receipt_no` is
  outside the SQL fragment (`internal/sqllowering` ORDER_FIELD_NOT_SELECTED);
  the page now selects `receipt_no, department`. The ledger model charged it
  no Dependency; on the single-product V5 path every visible cell's witness
  enters Dependency (`commitUngrouped`), so the page charges its rows'
  department cells. The model's per-row fact is the row fact
  (`ordinal.RowRefs.Row`; the task's department scope is not a caller
  predicate), and a page SELECTing department adds the department cell. The
  rule changes no other statement the strategy sends. A2 is restated as the
  corrected page settling with exactly the modelled status, rows and charges;
  replayed against the corrected model, the -04 owner-wide samples have no
  divergence. The pinned E6 grid is unchanged (it pins no Dependency count).
- Lowering gate: `TestInformedAdversaryStatementsLowerUnderEachTierGrant`
  pushes every statement shape the planner can send, under each tier's grant,
  through the production lowering, QueryPlan compiler and SQL policy, and
  keeps the retired page shape refused.
- Frozen owner tier: cells `adversary-informed-v1/{k1,k2}/owner` on the
  adversary-owner profile, grant `receipt_no, amount` (per-tier approved
  columns in the adapter, the evidence and the validator); the planner sends
  no department page there. Simulated: 6.00 bits at k = 1 and 2 (plain
  channel; the Release channel through receipt-prefix counts has capacity 4.32
  and 5.46), bound log2 N(kB_Q, floor(B_O/2)) 17.54 and 23.76.
- Terminal failures: SETTLEMENT_TIMEOUT, or any reply flagged
  `terminal_failure`, is the attempt status `terminal_failure` (the run stops;
  A5 is refuted), and the attempt records `terminal_failure` and
  `terminal_error_code`. An executor error mid-run keeps the attempts already
  made and the counters read in the failed sample (stop reason
  `aborted_by_execution_error`).
- Shape after C4: 21 profile deployments x 3 = 63 records; 181 profile cells
  + 72 deployment-free = 253 cells; 10,644 profile + 20,046 deployment-free =
  30,690 measured samples. The registry digest changes (`e7571f7c…` →
  `0b17f6a1…`), so the activation fixed point must be rebuilt; schema
  attestations do not change (no Catalog or closure changed).

## What v1.14 does NOT contain yet

- paper macros for the promoted and extension experiments (the pipeline loads
  v1.14 evidence and checks it against the derived shape, but computes
  statistics only for the v1.13 experiments);
- live confirmation: every extension cell is implemented and unit-tested, none
  has run against a deployment (see the activation fixed point below and the
  pilot list of the work package report).

### Split campaign record v2

The split finalizer writes `taskgate-final-v5-split-publication-campaign-v2`:
the deployment-free segments are a list `deployment_free_segments` of
`{id, experiment_id, cells, fresh_executions, evidence_sha256}`, so a segment
of any protocol experiment can be sealed. The v1 fields
`scale_non_profile_cells` and `compiler_non_profile_cells` are still written
(the sums of those experiments' segments) for v1 readers. v1 records (the
sealed formal-v111/v113 campaigns) remain readable:
`experiment.DecodeSplitPublicationSummary` and the paper pipeline accept both,
checked against a byte copy of the sealed formal-v113-publication-05 record;
the launcher and seal-script gates compare the segment list with the derived
shape.

## What does not change

No sealed run, oracle manifest, budget or Sample byte of an earlier release is
modified; formal-v113-publication-05 stays the cited campaign and its macros
recompute byte-identically. Acceptance rules and statistics are byte-identical.
No production Gateway code changes in this release.

## Execution evidence that does not carry across the release

Activation evidence pins its contract release. The v1.13
`config/profiles/activation-support-v1.json` is withdrawn; regenerating the
registry under v1.14 marks every profile not activation-supported and
reprojects never-activated profile Catalogs from the live Catalog.

Profile projection rule (author decision 2026-12-01): a profile Catalog never
carries a Product's `eligibility` block. Eligibility (kb-dev K1.5: subject
attributes such as `job_family`, read from `config/principal-attributes.yaml`
by the demo Gateway) serves the Knowledge Products deployment, which is outside
the paper; the sealed v1.13 campaign measured these profiles without it, and
the next campaign measures the same contract. `final-v5-profile` drops the
field when it projects a profile Catalog from the live Catalog; the live
Catalog keeps it for the demo. K1.5 added nothing else to `config/catalog.yaml`
(principal attributes live in a separate file the profile Catalogs never
reference; no route or budget changed), and Knowledge Products are not in any
profile closure. With the rule, all 24 profile Catalogs are byte-identical to
their v1.13 bytes, including the four that hold `expense_detail`
(benign-recipe `90c07600…`, benign-x2 `2f27bb5e…`, benign-x4 `c363fe2c…`,
expense-detail `924d385e…`). The live
activation fixed point (activation-support → route matrix live → both
`-verify` PASS), the contract SQL executability manifest
(`contracts/sql-executability-v1.json`, still v1.13; needs a disposable
benchmark deployment) and the author's dataset binding follow after the
registry is final, before any v1.14 campaign.
