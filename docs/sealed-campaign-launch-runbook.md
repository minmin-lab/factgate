# Sealed v1.14 campaign: launch runbook

Status: prepared 2026-12-02; last revised for `origin/pvldb` 9dd1e3ad plus the
launch3 patches (one shared deployment-free implementation). Nothing here has
started a deployment or a formal build. The gate dry run of §2 was last repeated
on a6033b83 (rule C) and must be repeated on the sealed commit before launch.

## 1. Launch arrangement

* **Tree.** A dedicated clone nobody else uses for ~44 h, e.g. `~/factgate-sealed`
  (never `~/factgate`, never a tree another agent works in):

      git -c safe.directory='*' clone --branch pvldb /mnt/c/AI/repos/wuminmin/factgate ~/factgate-sealed
      cd ~/factgate-sealed && git checkout -b sealed/v114 && git push origin sealed/v114
      install -m 600 ~/factgate/.env .env          # the only required ignored file

  The binding is not in the tree; the launcher reads
  `~/.taskgate-signing-backup-v114/publication-binding.json` (mode 600).
* **Branch.** `launch-formal-campaign.sh` takes `git rev-parse --abbrev-ref HEAD`,
  fetches `origin/<branch>` and requires HEAD to equal it; the formal Gateway build
  (`evaluation/internal/formalbuild/source.go`) refuses a detached HEAD and also
  requires `origin/<branch>` == HEAD. Neither checks *which* remote `origin` is,
  so the Windows checkout as origin is accepted by every gate (tested: a clone of
  2ad5a4f1 on `pilot/sealed-v114-rehearsal`, pushed to the Windows checkout, passes
  the branch gate). A never-moving branch `sealed/v114` at the sealed commit is the
  recommended name; no gate requires Gitea. `seal-and-register-formal.sh` later
  requires HEAD == the submission commit, so the tree must stay on that commit
  until sealing.
* **Recorded source commit.** `TASKGATE_SUBMISSION_COMMIT=$(git rev-parse HEAD)`,
  echoed in the `launch:` line (now also with branch and the qualification dirs)
  and carried by every deployment record, execution proof and the split manifest.
* **Environment the launcher does not set.** Export before launching (inherited):

      export TASKGATE_FORMAL_BUILD_GOPROXY=https://goproxy.cn,direct
      export TASKGATE_FORMAL_BUILD_GOSUMDB="sum.golang.org https://goproxy.cn/sumdb/sum.golang.org"
      export TASKGATE_FORMAL_BUILD_DEBIAN_MIRROR=http://mirrors.tuna.tsinghua.edu.cn
      export TASKGATE_EVIDENCE_MIRROR=/mnt/c/AI/factgate-home/evidence

* **Launch.**

      cd ~/factgate-sealed && CAMPAIGN_ID=formal-v114-publication-01 nohup setsid bash -lc \
        'evaluation/final-v5-wsl2/scripts/launch-formal-campaign.sh; echo LAUNCH_EXIT=$?' \
        > ~/logs/formal-v114-publication-01.out 2>&1 < /dev/null &

  `CAMPAIGN_ID` is now required (the old default named a v1.13 campaign).

## 1a. Host clock (2026-12-03)

The WSL kernel tick (adjtimex) had been moved off 10000, so CLOCK_MONOTONIC
ran 2-9 % fast and every timed number was long, and systemd-timesyncd stepped
the wall clock back 1-5 s about every 30 s, which made the Gateway write a
`consumed_at` before `created_at` and refuse settlements ("规范 Parquet 正在恢复").
The author fixed the host on 2026-12-03 09:00. **The repair commands are run
by the author in person** (root), never by an agent:

    systemctl disable --now systemd-timesyncd
    busybox adjtimex -t 10000 -f 0        # restore later: systemctl enable --now systemd-timesyncd

**Re-check after every WSL restart** (a restart can bring timesyncd and a
moved tick back): `python3 evaluation/final-v5-wsl2/scripts/clock-check.py
--preflight` (60 s, no root). The publication preflight runs the same check
and refuses to launch unless tick == 10000, systemd-timesyncd is not active,
and CLOCK_MONOTONIC / CLOCK_MONOTONIC_RAW over 60 s is within 1 +/- 0.0005.
During the run the monitor samples the clock every minute
(`~/logs/<id>.clock.log`) and writes `~/logs/<id>.ALARM` on any violation or
backward wall-clock step. Each deployment's `environment.json` keeps the
sample (`host.clock`: tick, timesyncd, ratio) for the paper's description of
the timing environment.

## 2. Gates (dry run, `~/pilotwork/sealed-gates.sh`)

All exercised without a deployment, CPU niced, GOMAXPROCS=2:

| gate | result |
|---|---|
| `.env` present; binding present, not a symlink, mode 600, not placeholder | pass |
| clean worktree; HEAD == fetched `origin/<branch>` | pass |
| `raw/<campaign>` absent; base images of `formal-build/base-images.json` present | pass |
| evidence mirror root resolves and is writable | pass |
| `preflight-wsl2.sh --mode publication` (memory, CPUs, no swap, 720 G free, docker restarts 0) | pass |
| three v1.11 attestation-footprint qualifications present; footprint digest and `Require` against the v1.14 result-heavy / exposure-scale / provsql catalogs, required environment and the pinned PostgreSQL image | pass |
| `final-v5-campaign-plan -campaign-class publication -require-ready` | pass: 21 deployments × 3, 181 profile cells, 72 deployment-free cells in 6 segments |
| `final-v5-split-publication -validate-plan` | pass: total 253 cells |
| adapter build, `--validate-binding` (schema 2, valid), `--capabilities` covers every planned experiment | pass |
| `compose-host-preflight.sh` (8 host ports free, no Compose residue) | pass while the rehearsal was idle; must be re-run at launch |
| formal Gateway build, snapshot indexes, health, observer topology, measurements | not exercised (needs the slot) |
| split finalization / jq shape gate / seal | exercised piecewise on real and fixture records, see §8 |

## 3. Attestation-footprint qualification

Consumed: `deployment_finalizer_v3` requires `TASKGATE_FINAL_V5_ATTESTATION_QUALIFICATION`
and `..._POSTGRESQL_IDENTITY` and calls `Footprint.Require` with the activated
catalog's ExpectedSchema digest/count, the required PostgreSQL environment and the
observed image. The v1.11 records still satisfy all three for v1.14 (checked with
the repository's own `catalogschema.Build` and `Require`), so no redo is needed.
If one is ever needed: `QUALIFICATION_ID=... PROFILE_CATALOG=... PROFILE_ID=...
qualify-attestation-footprint.sh` (own Compose project, needs the slot, ~5 min
each), then point the launcher at it with `QUALIFICATION_{ARTIFACT,SCALE,PROVSQL}_DIR`.

## 4. Second half and what can fail at the end

After the last deployment the runner executes the six deployment-free segments,
then `final-v5-split-publication` and a `jq` shape gate. **Bug fixed here:** the
split finalizer accepted a fresh PostgreSQL backend only for
scale-outcome-merkle and compiler and `none` for every other segment, while the
launcher (truthfully) records `fresh_postgresql_process` for naiveledger and
mutation, `grain_tool_per_arm` and `martload_tool_per_cell`. Unpatched, the sealed
campaign would have been refused at its very last step. The finalizer now uses a
per-segment table that a test keeps in step with the launcher table.

**The deployment-free half has one implementation**
(`scripts/deployment-free-lib.sh`): the segment table, each execution's
backend (fresh PostgreSQL; for mutation the db/init business database
`travel_demo` with `gateway_reader`), the runner (built once into
`source/runners/`, executed directly so exit 3 reaches the launcher) and the
rule-C classification. `run-profile-campaign.sh` (publication), the re-run
script (which executes the launcher's marked region) and the rehearsal
`run-nonprofile-smoke.sh` (pilot) all call it; only the config's class, the
execution-proof schema and the group finalization (pilot record vs split)
differ by class. A rehearsal therefore exercises the formal path's
per-execution code. This removed three "smoke and launcher differ" defects:
the segment backends the split expected, the mutation backend and runner
exit 3 (np-reh-02), and the identity query against a database the mutation
container does not have (np-reh-03, 2026-12-02). The radix replay check no
longer compares `pg_total_relation_size` (autovacuum map forks; 274f26df).

The launcher does not seal, sign or tag. Afterwards, by hand:
`seal-and-register-formal.sh` (HEAD must equal the submission commit) and any
tag. Nothing is signed after the run: the signed input is the dataset binding
(author decision, 2026-12-09). The mirror watcher's
`FINAL_VERIFY` must show `MIRROR_DONE` before the local raw tree is touched.

## 5. Failures during the run (rule C, author decision 2026-12-02)

Rule C is recorded in AMENDMENT-v1.14 ("Author decisions recorded").

* Warmups, profile and deployment-free: every warmup outcome is retained in
  the raw JSONL and counted (`warmup_total`, `warmup_failed`,
  `warmup_failures` per cell); a failed warmup never stops anything. The
  launcher gate of a profile deployment reports `pass_with_warmup_failures`
  and the `P30-STAGE: cells=` line shows `warmup_failed=`; a deployment-free
  execution proof is `pass_with_warmup_failures`.
* Profile deployment, failed measured sample: the launcher gate refuses the
  cell and the campaign stops. Deployment not healthy / Compose failure:
  `deployment-failure.json`, stop. Profile deployments are never re-run.
* Deployment-free failed measured sample: the execution is recorded `fail`
  where it is known (runner exit 3 or a non-passing measured line); the
  remaining executions and segments still run; the launcher exits 1 before
  the split. Every record stays on disk.
* Then, and only if all 63 profile deployments passed, the deployment-free
  half may be re-run once, as a whole:

      cd ~/factgate-sealed            # the sealed tree, untouched
      DEPLOYMENT_FREE_RERUN_REASON='<segment>: <execution, sample, error class>' \
      TASKGATE_DATASET_BINDINGS=$HOME/.taskgate-signing-backup-v114/publication-binding.json \
      nohup setsid bash -lc 'evaluation/final-v5-wsl2/scripts/rerun-deployment-free-half.sh formal-v114-publication-01; echo RERUN_EXIT=$?' \
        > ~/logs/formal-v114-publication-01.rerun.out 2>&1 < /dev/null &

  It refuses a segment argument or selection, a finalized campaign, a second
  re-run, a half without a failed group, a reason not naming a failed
  segment, a different commit or dirty tree, a different binding, a changed
  adapter, a re-derived plan that differs, a profile half that does not pass
  the split's validation, a missing backend image. It moves the failed half to
  `deployment-free-attempts/attempt-1` (manifest `attempt-1.sha256`), writes
  `deployment-free-rerun.json` and runs the launcher's own deployment-free
  section (between the `>>>`/`<<<` markers) through the split. The evidence
  mirror must also pick up `deployment-free-attempts/` (it is inside the
  campaign root). A second failure ends the campaign: new campaign id.
* SSH/network outage of the controller: no effect (detached on the host).

## 6. Monitoring

The launcher starts `campaign-monitor.sh` detached. One short read:

    cat ~/logs/formal-v114-publication-01.monitor; ls ~/logs/*.ALARM 2>/dev/null

Alarm when no retained file changes for longer than the stage threshold
(snapshot indexes with scale-e7 60 min, other indexes/build 30, deployment-free
segments 150, otherwise 45), the runner vanished without an exit line, the
campaign ended non-zero, free disk < 100 GiB, available memory < 8 GiB, or the
mirror reported a failure.

## 7. Time and resources (estimate)

63 profile deployments: first scale-e7 ~26 min to healthy, others ~5 min;
throughput 3 × ~82 min; adversary 15 × ~5 min; the rest from the plan.
Deployment-free (measured on this host, FACTS.md §6): compiler ~2 min,
scale-outcome-merkle 2 h 19 (np-reh-02), naiveledger 1 h 53, martload 2 h 15,
mutation backend db/init ~22 s; mutation and grain not yet measured end to end
(estimates ~2 h and ~3.5 h). Total ~40–48 h. Disk: 720 G
free; the full artifact dumps are pruned after mirroring.

## 8. Post-measurement path exercised before launch (2026-12-02)

No reduced plan exists: `ValidateSplitPublicationPlan` requires the full
publication shape, `run-profile-campaign.sh` publication class requires the
full `-require-ready` plan and three repetitions, and a pilot campaign never
runs the deployment-free half or the split. So the end of the run was
exercised piecewise on real records, with class-dependent fields rewritten
by test-fixture scripts (`~/pilotwork/promote.sh`, `promote_profile.py`;
never evidence):

* Deployment-free half: the rehearsal smoke runs the same per-execution code
  as the formal launcher (deployment-free-lib.sh); each segment of the rehearsal goes through the
  smoke's own finalizer (pilot class) and, rewritten to the publication form
  the formal launcher writes, through `validateNonProfileRawFiles`,
  `FinalizeNonProfileRun` and `SealRun` (`~/pilotwork/segcheck.sh`, run per
  segment as it ends by `~/pilotwork/postcheck-watch.sh`; log
  `~/logs/postcheck-<rehearsal>.log`, alarm `~/logs/postcheck-<rehearsal>.ALARM`).
* Profile half: real pilot deployments through `validatePublicationProfileRecord`
  and the publication-class sample gate. Pilot records legitimately differ in
  class fields, the per-experiment config (pilot: one deployment, one sample
  per cell, no protocol bindings) and, because the pilots ran with a binding
  that does not validate strictly, the environment's Dataset section; with the
  signed binding `record-environment.sh` writes `dataset_binding_sha256` equal
  to the binding file SHA (checked). Every publication config the launcher
  generates for the 13 profile experiments and 6 segments loads.
* Join: the split's own constructor and validator build a full-shape
  `campaign-evidence.json`; the launcher's terminal `jq` gate accepts it and
  `seal-and-register-formal.sh` verifies and registers a full-shape fixture
  tree (63 records, 10,644 measured samples, 14 execution proofs).

Defects found and fixed:
* publication finalizer held naiveledger, grain, martload and mutation samples
  to a TaskGate root hash and a Gateway Receipt/AVAILABLE artifact the runner
  already exempts them from (`toolManagedRoots`); the real naiveledger records
  were refused in publication form.
* `--register` kept the previous campaign's `launched_at`, `sealed_at` and
  `host` (v1.13 host and Gateway image) and re-indented the pointer file.

## 9. After the run (author / coordinator)

    cd ~/factgate-sealed                       # still at the sealed commit
    tail -3 ~/logs/formal-v114-publication-01.out     # FORMAL_EXIT=0, P30-STAGE: mechanism=pass
    grep -c MIRROR_DONE ~/logs/nas-mirror-formal-v114-publication-01.log
    evaluation/final-v5-wsl2/scripts/seal-and-register-formal.sh formal-v114-publication-01
        # asserts: split record v2 pass/publication/formal; 181+72=253 cells by
        # experiment; plan digest; submission commit == HEAD; 63 records bound;
        # every non-warmup profile sample pass and eligible (10,644; 181 cells);
        # 14 execution proofs, all pass or pass_with_warmup_failures, their
        # warmup_failed equal to the raw; warmup totals reported; a
        # deployment-free re-run, if any, matches the sealed record and its
        # retained attempt is intact (then the paper must state the re-run)
    LAUNCHED_AT=<UTC from the launch: line> CAMPAIGN_HOST='<host, formal Gateway image>' \
      evaluation/final-v5-wsl2/scripts/seal-and-register-formal.sh formal-v114-publication-01 --register
        # switches publication-evidence-v1.json (id, path, evidence digest,
        # commit, release final-v5-contracts-v1.14, 63 records, cells, launch,
        # seal, host); commit and push it on pvldb
    # then: paper evidence regeneration and paper-final-check (P9H precedent:
    # the v5-outcome chain may need rebuilding if its anchor commit differs)

Nothing in the post-run path signs anything: the signed input is the dataset
binding (session #4, already installed). Contract tags are annotated, unsigned
and author-only (`final-v5-contracts-v1.10` is the latest on Gitea and
locally; `final-v5-contracts-v1.14` is free). No script reads a tag.
