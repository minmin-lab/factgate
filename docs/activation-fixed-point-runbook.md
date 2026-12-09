# Activation fixed point: runbook

The Final-V5 profile registry records, per profile, whether the profile has been
activated live (`activation_supported`). That fact may only come from execution
evidence of the current contract release, and the evidence itself pins the
registry digest. After any change that regenerates the registry or bumps the
contract release (a new profile, a closure change, a release such as v1.14), the
committed activation support is invalid; until it is rebuilt every profile is
"not ready", `final-v5-campaign-plan -require-ready` refuses, and no pilot or
publication campaign can launch. This runbook rebuilds it: one live deployment
that activates every registered profile, followed by an offline loop that
regenerates the generated files until a pass changes nothing (the fixed point).

It was written while doing the v1.14 fixed point on evo-x3 (WSL2 Ubuntu-22.04,
32 threads, 94 GiB) on side branch `pilot/v114-fixedpoint-02`
(origin/kb-dev `d571a29a`, 26 registered profiles). Timings below are from that
run (fp-v114-09, the first run that completed every stage).

## Prerequisites

- A checkout whose branch is published (`HEAD == origin/<branch>`) and whose
  tree is clean; the formal Gateway build refuses anything else. Use a side
  branch named `pilot/...` when the evidence should not land on the main line.
- The registry, profile Catalogs and intersection already regenerated for the
  final profile set (`go run ./evaluation/cmd/final-v5-profile`, then `-verify`).
  The fixed point must be the last step that touches `config/profiles/`.
- `.env` at the repository root (compose secrets) and the pinned base images
  present locally (`formal-build/base-images.json`).
- A dataset binding file. Activation records the binding digest but does not
  consume the private sections; the placeholder
  `evaluation/final-v5-wsl2/raw/.placeholder-dataset-binding.json` that
  `launch-profile-pilot.sh` creates is sufficient.
- A Go module proxy reachable from inside a Docker build. On this host
  `proxy.golang.org` is not reachable without the exit node, so set
  `TASKGATE_FORMAL_BUILD_GOPROXY=https://goproxy.cn,https://proxy.golang.org,direct`
  (transport only; `go.sum` decides the bytes; the build manifest records it).
- No other deployment on the host (the run binds the standard host ports
  8082/8092/... and takes ~23 GB of memory at its peak).

## The two scripts

The live half is `fixedpoint-live2.sh <run-dir> --repo <clone> [--from <stage>] [--teardown-only]`
and the offline half is `fixedpoint-offline.sh <run-dir> [--repo <clone>]`; both
are reproduced in the appendix. `<clone>` is a dedicated, clean clone on a
published branch (fp-v114-10 used `~/factgate-fp`), never a tree a rehearsal
runs from. (fp-v114-09 ran an earlier version of the live script with the
same stages that always tore down; the resumable version replaces it.) Run the
live half detached and with an explicit end marker, because it outlives any
interactive session:

```sh
nohup setsid bash -lc '~/pilotwork/fixedpoint-live2.sh ~/pilotwork/fp-v114-NN --repo ~/factgate-fp; echo FP_EXIT=$?' \
  > ~/logs/fp-v114-NN.log 2>&1 < /dev/null &
```

Every stage prints `FP-STAGE <utc> <stage> ...`; every external step runs under a
wall-clock limit and a stage that overruns prints
`FP-STAGE ... TIMEOUT stage=<name> limit=<n>min`, kills its whole process group
and ends the run with exit 124. Poll the log with bounded waits; the last line
is always `FP_EXIT=<code>`.

## Steps, commands, outputs, timings

Measured on evo-x3 (runs fp-v114-06 to fp-v114-09, 2026-12-01). Peak host
memory during a run is about 23 GB; disk use rises by up to ~80 GB while the
full snapshot dump and the per-profile copies coexist (the script deletes the
full dump as soon as the per-profile artifacts are materialised).

| Stage | Command (inside the script) | Produces | Time | Limit |
|---|---|---|---|---|
| tools | `go build` of final-v5-gateway-build, -profile-activate, -profile-artifacts, -profile-attest, -route-matrix, -cache-isolation-live | `$run/source/bin/*` | < 1 min | 10 min each |
| `build` | `final-v5-gateway-build build -root . -tag taskgate-final-v5-gateway:<commit> -manifest-out … -compose-override-out … -dataset-binding <placeholder> -profile-registry config/profiles/registry.json` with `TASKGATE_FORMAL_BUILD_{GOPROXY,GOSUMDB,DEBIAN_MIRROR}` set | formal image, build manifest (records the three transport inputs and every installed package=version), immutable-ID Compose override | 1 min (57-63 s in six runs) | max(20 min, 2.5 x measured); 3 attempts on timeout |
| `phase1` | `docker compose … up -d` of the business/control PostgreSQL, OA, object store, the five snapshot-index jobs (scale-e7 included) and the eight-publication sidecar installer | a healthy deployment with all snapshot indexes compiled and installed | 24-25 min to healthy (scale-e7 is ~21 min of it); `compose up -d` itself blocks until the index chain has run | 60 min for the whole phase |
| `attestation` | `final-v5-profile-attest -root . -dsn <gateway_reader DSN> -out <run-relative path>` | per-profile schema attestations of this deployment, compared with `config/profiles/schema-attestations-v1.json` ignoring `generated_at` | 5 s | 10 min |
| `artifacts` | copy the `snapshot-index-artifacts` volume, then `final-v5-profile-artifacts --source … --destination … --manifest-out …` | one artifact directory per profile and a combined manifest | 6 min, 19.3 GB | 15 + 15 min |
| `route_matrix` | `final-v5-route-matrix -mode live -activation-evidence-dir $run/activation -out … -activator-binary … -compose-project … -compose-files … -deployment-id deployment-01 -dataset-binding … -profile-artifact-root … -profile-artifact-manifest … -ready-timeout 10m` | one activation record per profile (26) and the outside-Product route matrix (331 probes) | 5.7 min | 150 min |
| `same_query` | `final-v5-cache-isolation-live -root . -evidence-out … -compose-project … -compose-files … -deployment-id deployment-01 -current-profile-id <last activated> -activation-sequence <last+1> -profile-artifact-root … -profile-artifact-manifest … -activation-evidence-dir $run/switch-activation` | same-query cross-profile live evidence | 2.8 min (6 overlapping profile pairs) | 45 min |

A complete live half therefore takes about 40 minutes (fp-v114-09: 17:09:27Z to 17:49:53Z); the first deployment
after a host restart takes a few minutes longer (images, page cache).

A failed stage leaves the deployment up. Rerun only that stage and the ones
after it with `fixedpoint-live2.sh <run-dir> --from <stage>`; tear the
deployment down with `--teardown-only` when done (the script tears down by
itself only after the last stage succeeds, or with `--teardown-on-failure`).

## Offline half: the fixed point

Run in the checkout of the side branch (clean, on the commit the live run
built), with the live run directory as argument:

```sh
cd ~/wp-proto            # side branch checked out, tree clean
bash ~/pilotwork/fixedpoint-offline.sh ~/pilotwork/fp-v114-09
```

Each pass runs, in this order and only through the repository's own tools:

1. `final-v5-route-matrix -mode aggregate -activation-evidence-dir <run>/activation -out evaluation/final-v5-wsl2/profiles/outside-product-route-matrix-v1.json`
   re-derives the matrix from the activation records against the registry as it
   now is (the matrix pins the registry digest);
2. `final-v5-cache-isolation -same-query-live-evidence <run>/same-query-live.json -out evaluation/final-v5-wsl2/profiles/semantic-cache-isolation-evidence-v1.json`
   recomposes the isolation evidence (it pins the matrix and the registry);
3. `final-v5-activation-support -evidence-dir <run>/activation` writes
   `config/profiles/activation-support-v1.json` (it pins the registry, matrix and
   isolation evidence);
4. `final-v5-profile` regenerates the registry, coverage and intersection from
   the activation support.

The loop stops when a pass changes none of those files. The v1.14 fixed point
took three passes and 5 seconds: pass 1 applied activation support (registry
`87d488d5` -> `e7571f7c`), pass 2 re-pinned the matrix, isolation and support
to the new registry, pass 3 changed nothing. The script then runs the checks:
`final-v5-activation-support -verify`, `final-v5-profile -verify`,
`final-v5-route-matrix -mode aggregate … -verify`,
`final-v5-campaign-plan -verify-shape`; afterwards run
`evaluation/final-v5-wsl2/scripts/validate.sh` and
`final-v5-campaign-plan -campaign-class publication -require-ready` (21/21
ready after the v1.14 fixed point) and commit the changed generated files:
`config/profiles/{registry.json,activation-support-v1.json}`,
`evaluation/final-v5-wsl2/profiles/{outside-product-route-matrix-v1.json,semantic-cache-isolation-evidence-v1.json,profile-coverage-v1.2.json}`
(and `schema-attestations-v1.json` when the attestation stage changed it). The
activation records and the same-query evidence stay in the run directory; the
committed evidence pins them by digest.

## What can go wrong and how it showed up

Nine live runs were needed for v1.14; only the ninth was a measurement run,
every earlier failure was environmental or in the driver script. In order:

| Run | Symptom in the log | Cause | Fix |
|---|---|---|---|
| fp-v114-01 | log stops after `formal_gateway_build_start`, no end marker | the builder's `go mod download` failed after 70 min on proxy.golang.org stream errors; the exit trap was installed after the build step | trap first; module proxy `goproxy.cn` first |
| fp-v114-02 | build running for 25 min at 0 % CPU | the host's exit node was switched off under the build's open connections; Go has no read timeout on them | per-stage wall-clock limits that kill the whole process group |
| fp-v114-03 | `TIMEOUT stage=phase1_compose_up limit=15min` | `docker compose up -d` does not return until the snapshot-index chain (scale-e7 ~21 min) has run | give compose-up the whole phase budget (60 min) |
| fp-v114-04, -05 | `TIMEOUT stage=formal_gateway_build` | the build stalled in `apt-get update` against deb.debian.org (every layer is rebuilt; `--no-cache`) | Debian mirror as a recorded build input (`TASKGATE_FORMAL_BUILD_DEBIAN_MIRROR`); proxy.golang.org/sum.golang.org unreachable, so `TASKGATE_FORMAL_BUILD_GOSUMDB` through goproxy.cn; measured build ~1 min |
| fp-v114-06 | attestation stage exits 1 after 5 s | `final-v5-profile-attest` joins `-out` to `-root`; an absolute path doubled | pass a repository-relative path |
| fp-v114-07 | `attestation_mismatch 2 differing lines` | only the header differed: the committed attestations still said `contract_release v1.13`; all 26 digests equal | commit the tool's output (`da401818`) |
| fp-v114-08 | route matrix PASS, then `same_query_start` fails in 5 s | `final-v5-cache-isolation-live` also joins `-registry` to `-root` | keep its repository-relative default |
| fp-v114-09 | all stages pass in 40 min | | |

Lessons that the scripts now encode: an explicit end marker from a detached
wrapper (`…; echo FP_EXIT=$?`), a wall-clock limit per stage with the stage name
in the message, keeping the deployment up when a late stage fails and resuming
with `--from <stage>` (three late failures each cost a ~25-minute phase 1), and
a dry invocation of a stage's command line before relying on it: run the tool
against a non-existent Compose project with dummy DSNs; it must get past loading
the registry and fail only on the connection.

Other things to recognise:
- Two `final-v5-*` tools (`-profile-attest -out`, `-cache-isolation-live
  -registry/-product-intersection`) take repository-relative paths only.
- After a contract release, the old `activation-support-v1.json` must be absent
  (or regenerated); `final-v5-profile` refuses one that names another release.
- `final-v5-activation-support -verify` passes when the manifest is absent (all
  profiles unsupported); only `-require-ready` and the targeted-run tests show it.
- A failed run leaves the full snapshot dump (~19 GB) and per-profile copies in
  the run directory; delete them.

## Result of the v1.14 run

Side branch `pilot/v114-fixedpoint-03` = origin/kb-dev `80438771` + the
formal-build transport patch (`1b0263b4`) + schema attestations recomputed from
this bootstrap (`da401818`, header only: `contract_release` v1.13 -> v1.14) +
the fixed-point evidence (`132cb675`):

- live: 26/26 activations PASS, route matrix 331 probes / 0 failures, same-query
  6/6 pairs PASS, attestations equal to the committed ones;
- offline: activation support 26/26, registry `87d488d5` -> `e7571f7c`, fixed
  point after three passes;
- `validate.sh` passes every step (contract SQL executability SKIPPED without a
  disposable benchmark database), `final-v5-campaign-plan -campaign-class
  publication -require-ready` reports 21/21 deployments ready, and the two
  tests that need activated profiles
  (`TestTheCommittedExposureScaleProfileUsesOnlyItsActivatedProfileCatalog`,
  `TestRQ5DynamicCatalogFamilyProfileBindingAndForgedGenerator`) pass again.

Repeat the whole procedure whenever the registry changes again (a new profile,
a closure or Catalog change, a contract release); activation evidence pins the
registry digest and does not carry over.

## Appendix: scripts

These are the versions that produced fp-v114-10 (the run behind d3bf4da6),
copied verbatim on 2026-12-02. They differ from the earlier appendix in three
places found during the v1.14 runs: `--repo <clone>` (run from a dedicated
clone instead of `~/factgate`), the last activation sequence is read with
`find ... -print0 | xargs -0 cat` (an empty `switch-activation/*.json` glob
under `pipefail` ended fp-v114-10's first attempt), and the offline half checks
a clean tree and tolerates absent files when it digests the outputs.

### fixedpoint-live2.sh

```bash
#!/usr/bin/env bash
# Live half of the Final-V5 activation fixed point: one fresh isolated
# deployment with every snapshot publication compiled (scale-e7 included);
# schema attestations recomputed from its Business PostgreSQL; every registered
# profile activated in canonical order with its outside-Product route probes
# (final-v5-route-matrix -mode live); then the same-query cross-profile
# semantic-cache pairs (final-v5-cache-isolation-live).
#
# Usage:
#   fixedpoint-live2.sh <run-dir> --repo <clone>       fresh run, all stages
#   (--repo names the clean, published checkout to build and deploy from; it
#   defaults to the current directory's checkout)
#   fixedpoint-live2.sh <run-dir> --from <stage>       resume an existing run
#   fixedpoint-live2.sh <run-dir> --teardown-only      tear the run's deployment down
# Stages, in order: build phase1 attestation artifacts route_matrix same_query.
# A failed stage leaves the deployment up (it takes ~25 min to rebuild) so the
# failed stage can be rerun with --from; the deployment is torn down only after
# the last stage succeeds, or with --teardown-only / --teardown-on-failure.
set -euo pipefail
umask 077
run="${1:?run directory}"; shift
from=build teardown_on_failure=false teardown_only=false repo_arg=""
while (($#)); do
  case "$1" in
    --repo) repo_arg="${2:?clone path}"; shift 2 ;;
    --from) from="${2:?stage}"; shift 2 ;;
    --teardown-on-failure) teardown_on_failure=true; shift ;;
    --teardown-only) teardown_only=true; shift ;;
    *) echo "unknown argument $1" >&2; exit 2 ;;
  esac
done
stages=(build phase1 attestation artifacts route_matrix same_query)
from_index=-1
for index in "${!stages[@]}"; do [[ "${stages[$index]}" == "$from" ]] && from_index=$index; done
((from_index >= 0)) || { echo "unknown stage $from" >&2; exit 2; }
want() { local index; for index in "${!stages[@]}"; do [[ "${stages[$index]}" == "$1" ]] && { ((index >= from_index)); return; }; done; return 1; }

[[ -z "$repo_arg" ]] || cd "$repo_arg"
repo="$(git rev-parse --show-toplevel)"; cd "$repo"
[[ -z "$(git status --porcelain=v1 --untracked-files=all)" ]] || { echo "checkout is not clean" >&2; exit 2; }
branch="$(git rev-parse --abbrev-ref HEAD)"
[[ "$(git rev-parse HEAD)" == "$(git rev-parse "origin/$branch")" ]] || { echo "HEAD is not published" >&2; exit 2; }
commit="$(git rev-parse HEAD)"
if [[ "$from" == build && "$teardown_only" == false ]]; then
  [[ ! -e "$run" ]] || { echo "refusing to reuse $run for a fresh run" >&2; exit 2; }
  mkdir -p "$run"/{source,activation,switch-activation,full-artifacts,profile-artifacts}
  printf '%s\n' "$commit" >"$run/commit"
else
  [[ -d "$run" && -f "$run/commit" ]] || { echo "$run is not an existing run" >&2; exit 2; }
  [[ "$(cat "$run/commit")" == "$commit" ]] || { echo "checkout moved since $run started" >&2; exit 2; }
fi
run="$(cd "$run" && pwd)"
exec 3>&1
stage() { echo "FP-STAGE $(date -u +%FT%TZ) $*" >&3; }
export GOFLAGS=-buildvcs=false

# limit MINUTES STAGE COMMAND...: run COMMAND in its own process group and kill
# the whole group (a docker build client or child process included) when the
# stage outlives its wall-clock limit.
limit() {
  local minutes="$1" name="$2" pid deadline
  shift 2
  setsid "$@" &
  pid=$!
  deadline=$((SECONDS + minutes * 60))
  while kill -0 "$pid" 2>/dev/null; do
    if ((SECONDS > deadline)); then
      stage "TIMEOUT stage=$name limit=${minutes}min"
      kill -TERM -- "-$pid" 2>/dev/null || true
      sleep 10
      kill -KILL -- "-$pid" 2>/dev/null || true
      wait "$pid" || true
      [[ -n "${LIMIT_SOFT:-}" ]] && return 124
      exit 124
    fi
    sleep 5
  done
  wait "$pid"
}
deadline_check() {
  ((SECONDS <= stage_deadline)) || { stage "TIMEOUT stage=$1 limit=${stage_minutes}min"; exit 124; }
}

registry="$repo/config/profiles/registry.json"
binding="$repo/evaluation/final-v5-wsl2/raw/.placeholder-dataset-binding.json"
[[ -f "$binding" ]] || { echo "placeholder dataset binding missing" >&2; exit 2; }
override="$run/source/compose.formal-gateway.yaml"
bin="$run/source/bin"; mkdir -p "$bin"
compose_files=(compose.yaml compose.debug.yaml evaluation/final-v5-wsl2/compose.real-pilot.yaml
  evaluation/final-v5-wsl2/compose.provsql.yaml evaluation/final-v5-wsl2/compose.observer-v3.yaml)
# shellcheck source=/dev/null
source evaluation/final-v5-wsl2/scripts/formal-campaign-compose.sh
project="$(bash evaluation/final-v5-wsl2/scripts/deployment-project-name.sh \
  "$(printf 'fixedpoint\0%s\0%s' "$commit" "$(basename "$run")" | sha256sum | awk '{print $1}')" deployment-01)"
declare -a compose=()
export COMPOSE_PROJECT_NAME="$project"

sampler=""
success=false
teardown() {
  ((${#compose[@]})) || return 0
  "${compose[@]}" --profile '*' down --volumes --remove-orphans >>"$run/compose-down.log" 2>&1 || true
  stage "residue containers=$(docker ps -aq --filter "label=com.docker.compose.project=$project" | wc -l) volumes=$(docker volume ls -q --filter "label=com.docker.compose.project=$project" | wc -l) networks=$(docker network ls -q --filter "label=com.docker.compose.project=$project" | wc -l)"
}
on_exit() {
  local status=$?
  [[ -z "$sampler" ]] || kill "$sampler" 2>/dev/null || true
  if [[ "$success" == true || "$teardown_on_failure" == true || "$teardown_only" == true ]]; then
    stage teardown status=$status
    teardown
  elif ((${#compose[@]})); then
    stage "kept project=$project status=$status (resume with --from <stage>, or --teardown-only)"
  fi
  stage end status=$status
}
trap on_exit EXIT

if [[ "$teardown_only" == true ]]; then
  [[ -f "$override" ]] || { echo "no compose override in $run" >&2; exit 2; }
  taskgate_formal_campaign_compose compose "$project" "$override" "${compose_files[@]}"
  exit 0
fi

( while :; do printf '%s %s %s\n' "$(date +%s)" "$(free -m | awk '/^Mem:/{print $3}')" \
    "$(df -BM --output=used / | tail -1 | tr -dc 0-9)"; sleep 5; done ) >>"$run/resources.log" &
sampler=$!

for tool in final-v5-gateway-build final-v5-profile-activate final-v5-profile-artifacts final-v5-profile-attest \
    final-v5-route-matrix final-v5-cache-isolation-live; do
  [[ -x "$bin/$tool" ]] || limit 10 "go_build_$tool" go build -buildvcs=false -trimpath -o "$bin/$tool" "./evaluation/cmd/$tool"
done
activator="$bin/final-v5-profile-activate"

if want build; then
  # Transport inputs of the formal build (recorded in its manifest): modules and
  # the checksum database through goproxy.cn (proxy.golang.org and
  # sum.golang.org are unreachable from this host), apt through a domestic
  # mirror (deb.debian.org stalls for tens of minutes).
  export TASKGATE_FORMAL_BUILD_GOPROXY="${TASKGATE_FORMAL_BUILD_GOPROXY:-https://goproxy.cn,direct}"
  export TASKGATE_FORMAL_BUILD_GOSUMDB="${TASKGATE_FORMAL_BUILD_GOSUMDB:-sum.golang.org https://goproxy.cn/sumdb/sum.golang.org}"
  export TASKGATE_FORMAL_BUILD_DEBIAN_MIRROR="${TASKGATE_FORMAL_BUILD_DEBIAN_MIRROR:-http://mirrors.tuna.tsinghua.edu.cn}"
  build_limit="${FP_BUILD_LIMIT_MINUTES:-20}"   # max(20, 2.5 x measured ~1 min)
  stage formal_gateway_build_start limit=${build_limit}min
  build_status=1
  for attempt in 1 2 3; do
    rm -f "$run/source/formal-gateway-build.json" "$override"
    set +e
    LIMIT_SOFT=1 limit "$build_limit" "formal_gateway_build_attempt_$attempt" "$bin/final-v5-gateway-build" build \
      -root "$repo" -tag "taskgate-final-v5-gateway:$commit" \
      -manifest-out "$run/source/formal-gateway-build.json" -compose-override-out "$override" \
      -dataset-binding "$binding" -profile-registry "$registry" >>"$run/source/formal-gateway-build.log" 2>&1
    build_status=$?
    set -e
    [[ "$build_status" == 124 ]] || break
    stage formal_gateway_build_retry attempt=$attempt
  done
  [[ "$build_status" == 0 ]] || { stage formal_gateway_build_failed status=$build_status; exit "$build_status"; }
  chmod 600 "$override"
  stage formal_gateway_build_done image="$(jq -r .image_id "$run/source/formal-gateway-build.json")"
fi
[[ -f "$override" ]] || { echo "no formal Gateway override in $run" >&2; exit 2; }
taskgate_formal_campaign_compose compose "$project" "$override" "${compose_files[@]}"
deployment_files=("${compose_files[@]:0:4}" "$override" "${compose_files[4]}")
files_colon="$(IFS=:; printf '%s' "${deployment_files[*]}")"
# The admin token is process-only; a resumed run must reuse the token the
# deployment was started with, so it is kept (mode 0600) inside the run dir.
if [[ -f "$run/source/admin-token" ]]; then
  GATEWAY_ADMIN_TOKEN="$(cat "$run/source/admin-token")"
else
  GATEWAY_ADMIN_TOKEN="$(sha256sum /proc/sys/kernel/random/uuid | awk '{print $1}')"
  printf '%s\n' "$GATEWAY_ADMIN_TOKEN" >"$run/source/admin-token"
fi
export GATEWAY_ADMIN_TOKEN

if want phase1; then
  bash evaluation/final-v5-wsl2/scripts/compose-host-preflight.sh "$project" "${deployment_files[@]}"
  stage_minutes=60; stage_deadline=$((SECONDS + stage_minutes * 60))
  stage phase1_start project="$project" limit=${stage_minutes}min
  services=(business-postgres control-postgres oa-demo result-object-store result-object-store-init
    snapshot-index-detail snapshot-index-summary snapshot-index-result-heavy snapshot-index-scale-e7
    snapshot-sidecar-install final-v5-direct-postgres final-v5-provsql-postgres)
  jobs=(result-object-store-init snapshot-index-detail snapshot-index-summary snapshot-index-result-heavy
    snapshot-index-scale-e7 snapshot-sidecar-install)
  # compose up -d waits through the snapshot-index chain (scale-e7 ~21 min), so
  # it gets the whole phase budget (fp-v114-03 died at a 15-minute limit).
  limit 60 phase1_compose_up "${compose[@]}" up -d "${services[@]}" >>"$run/compose-up.log" 2>&1
  for service in business-postgres control-postgres oa-demo result-object-store final-v5-direct-postgres final-v5-provsql-postgres; do
    for attempt in $(seq 1 120); do
      state="$(docker inspect --format '{{.State.Health.Status}}' "$("${compose[@]}" ps -q "$service")" 2>/dev/null || echo unknown)"
      [[ "$state" == healthy ]] && break
      deadline_check phase1_health
      [[ "$attempt" == 120 ]] && { echo "$service never became healthy" >&2; exit 1; }
      sleep 2
    done
  done
  stage phase1_healthy
  for service in "${jobs[@]}"; do
    for attempt in $(seq 1 2400); do
      container="$("${compose[@]}" ps -aq "$service")"
      state="$(docker inspect --format '{{.State.Status}}' "$container" 2>/dev/null || echo pending)"
      if [[ "$state" == created && $((attempt % 15)) == 0 ]]; then
        "${compose[@]}" up -d --no-recreate "$service" >/dev/null 2>&1 || true
      fi
      if [[ "$state" == exited ]]; then
        [[ "$(docker inspect --format '{{.State.ExitCode}}' "$container")" == 0 ]] || { echo "$service failed" >&2; exit 1; }
        stage job_done "$service"
        break
      fi
      deadline_check "phase1_job_$service"
      sleep 2
    done
  done
else
  # Resuming: the deployment must still be up.
  for service in business-postgres control-postgres oa-demo; do
    state="$(docker inspect --format '{{.State.Health.Status}}' "$("${compose[@]}" ps -q "$service")" 2>/dev/null || echo absent)"
    [[ "$state" == healthy ]] || { echo "cannot resume: $service is $state in $project" >&2; exit 2; }
  done
  stage resume from="$from" project="$project"
fi

compose_json="$("${compose[@]}" config --format json)"
env_of() { jq -r --arg s "$1" --arg n "$2" '.services[$s].environment[$n] // empty' <<<"$compose_json"; }
urlencode() { printf '%s' "$1" | jq -sRr '@uri'; }
export TASKBOUND_ALICE_TOKEN="$(env_of gateway TASKBOUND_ALICE_TOKEN)"
export OA_ALICE_PASSWORD="$(env_of oa-demo OA_ALICE_PASSWORD)" OA_BOB_PASSWORD="$(env_of oa-demo OA_BOB_PASSWORD)"
control_port="$("${compose[@]}" port control-postgres 5432 | awk -F: 'END{print $NF}')"
business_port="$("${compose[@]}" port business-postgres 5432 | awk -F: 'END{print $NF}')"
export TASKGATE_FINAL_V5_CONTROL_DSN="postgres://postgres:$(urlencode "$(env_of control-postgres POSTGRES_PASSWORD)")@127.0.0.1:$control_port/$(urlencode "$(env_of control-postgres POSTGRES_DB)")?sslmode=disable"
export TASKGATE_FINAL_V5_BUSINESS_DSN="postgres://gateway_reader:$(urlencode "$(env_of gateway GATEWAY_DB_PASSWORD)")@127.0.0.1:$business_port/$(urlencode "$(env_of business-postgres POSTGRES_DB)")?sslmode=disable"
export TASKGATE_FINAL_V5_BUSINESS_OBSERVER_DSN="postgres://postgres:$(urlencode "$(env_of business-postgres POSTGRES_PASSWORD)")@127.0.0.1:$business_port/$(urlencode "$(env_of business-postgres POSTGRES_DB)")?sslmode=disable"
unset compose_json

if want attestation; then
  # Recompute the profile schema attestations from this deployment. Only
  # generated_at may differ from the committed registry; anything else stops
  # the run (with the deployment kept), because activation verifies against
  # the committed attestations. The tool joins -out to -root.
  stage attestation_start
  limit 10 schema_attestation "$bin/final-v5-profile-attest" -root "$repo" -dsn "$TASKGATE_FINAL_V5_BUSINESS_DSN" \
    -out "$(realpath --relative-to="$repo" "$run/schema-attestations-v1.json")" >"$run/attest.log" 2>&1
  if ! diff <(jq -S 'del(.generated_at)' config/profiles/schema-attestations-v1.json) \
            <(jq -S 'del(.generated_at)' "$run/schema-attestations-v1.json") >"$run/attestation.diff"; then
    stage attestation_mismatch "$(grep -c '^[<>]' "$run/attestation.diff") differing lines"
    exit 3
  fi
  stage attestation_equal
fi

if want artifacts; then
  stage artifacts_start
  rm -rf "$run/full-artifacts" "$run/profile-artifacts" "$run/profile-artifacts.json"
  mkdir -p "$run/full-artifacts" "$run/profile-artifacts"
  limit 15 artifacts_copy docker run --rm --volume "${project}_snapshot-index-artifacts:/data:ro" \
    --volume "$run/full-artifacts:/out" alpine:3.20 \
    sh -c "cp -R /data/. /out/ && chown -R $(id -u):$(id -g) /out" >>"$run/compose-up.log" 2>&1
  limit 15 profile_artifacts "$bin/final-v5-profile-artifacts" --source "$run/full-artifacts" \
    --destination "$run/profile-artifacts" --manifest-out "$run/profile-artifacts.json" >"$run/profile-artifacts.log"
  stage artifacts_done bytes="$(du -sb "$run/full-artifacts" | cut -f1)"
  rm -rf "$run/full-artifacts"
fi

if want route_matrix; then
  stage route_matrix_start
  rm -rf "$run/activation"; mkdir -p "$run/activation"
  limit 150 route_matrix_live "$bin/final-v5-route-matrix" -mode live -root "$repo" -registry "$registry" \
    -activation-evidence-dir "$run/activation" -out "$run/outside-product-route-matrix-v1.json" \
    -activator-binary "$activator" -compose-project "$project" -compose-files "$files_colon" \
    -deployment-id deployment-01 -dataset-binding "$binding" -profile-artifact-root "$run/profile-artifacts" \
    -profile-artifact-manifest "$run/profile-artifacts.json" -ready-timeout 10m >"$run/route-matrix.log" 2>&1
  stage route_matrix_done "$(jq -c '{status,profile_count,executed_probe_count,failed_probe_count}' "$run/outside-product-route-matrix-v1.json")"
fi

if want same_query; then
  # The runner continues the activation sequence of the route matrix; on a
  # resume after an earlier same_query attempt, its own switch evidence counts.
  # (find, not a glob: an empty switch-activation directory made cat fail
  # under pipefail in fp-v114-10.)
  last="$(find "$run/activation" "$run/switch-activation" -maxdepth 1 -name '*.json' -type f -print0 |
    xargs -0 cat | jq -rs 'sort_by(.activation_sequence) | last | "\(.activation_sequence) \(.profile_id)"')"
  stage same_query_start after="$last"
  rm -f "$run/same-query-live.json"
  # -registry and -product-intersection are joined to -root by this tool; keep
  # their repository-relative defaults (fp-v114-08 died on an absolute path).
  limit 45 same_query_live "$bin/final-v5-cache-isolation-live" -root "$repo" \
    -evidence-out "$run/same-query-live.json" -compose-project "$project" -compose-files "$files_colon" \
    -deployment-id deployment-01 -current-profile-id "${last#* }" -profile-artifact-root "$run/profile-artifacts" \
    -profile-artifact-manifest "$run/profile-artifacts.json" -activation-evidence-dir "$run/switch-activation" \
    -activation-sequence "$(( ${last%% *} + 1 ))" -ready-timeout 10m >>"$run/same-query.log" 2>&1
  stage same_query_done "$(jq -c '{status}' "$run/same-query-live.json" 2>/dev/null)"
fi
success=true
```

### fixedpoint-offline.sh

```bash
#!/usr/bin/env bash
# Offline half of the activation fixed point, run in a checkout of the side
# branch: compose the route matrix and semantic-cache isolation evidence from
# the live run, regenerate activation support and the registry, and iterate
# until a pass changes no generated byte.
# Usage: fixedpoint-offline.sh <live-run-dir> [--repo <clone>]
set -euo pipefail
run="$(cd "${1:?live run dir}" && pwd)"
[[ "${2:-}" != --repo ]] || cd "${3:?clone path}"
repo="$(git rev-parse --show-toplevel)"; cd "$repo"
[[ -z "$(git status --porcelain=v1 --untracked-files=all)" ]] || { echo "checkout is not clean" >&2; exit 2; }
export GOFLAGS=-buildvcs=false
matrix=evaluation/final-v5-wsl2/profiles/outside-product-route-matrix-v1.json
isolation=evaluation/final-v5-wsl2/profiles/semantic-cache-isolation-evidence-v1.json
generated=(config/profiles/registry.json config/profiles/activation-support-v1.json
  "$matrix" "$isolation" evaluation/final-v5-wsl2/profiles/profile-coverage-v1.2.json
  evaluation/final-v5-wsl2/profiles/product-intersection-v1.json)
# A file may not exist yet (the activation-support manifest is absent before
# the first pass), so a missing file digests as "absent" instead of failing.
digests() { local file; for file in "${generated[@]}"; do
  [[ -f "$file" ]] && sha256sum "$file" | cut -c1-64 || echo absent; done | tr '\n' ' '; }
for iteration in 1 2 3 4 5; do
  before="$(digests)"
  go run ./evaluation/cmd/final-v5-route-matrix -mode aggregate -activation-evidence-dir "$run/activation" -out "$matrix"
  go run ./evaluation/cmd/final-v5-cache-isolation -same-query-live-evidence "$run/same-query-live.json" -out "$isolation"
  go run ./evaluation/cmd/final-v5-activation-support -evidence-dir "$run/activation"
  go run ./evaluation/cmd/final-v5-profile
  after="$(digests)"
  echo "FP-OFFLINE iteration=$iteration changed=$([[ "$before" == "$after" ]] && echo no || echo yes) registry=$(sha256sum config/profiles/registry.json | cut -c1-16)"
  [[ "$before" != "$after" ]] || break
done
go run ./evaluation/cmd/final-v5-activation-support -verify
go run ./evaluation/cmd/final-v5-profile -verify
go run ./evaluation/cmd/final-v5-route-matrix -mode aggregate -activation-evidence-dir "$run/activation" -out "$matrix" -verify
go run ./evaluation/cmd/final-v5-campaign-plan -verify-shape
echo FP-OFFLINE done
```
