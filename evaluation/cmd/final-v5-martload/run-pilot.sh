#!/usr/bin/env bash
# Pilot-class E5 (mart workload admission and budget curve), runs in sequence.
#
#   evaluation/cmd/final-v5-martload/run-pilot.sh OUT_DIR [RUN ...]
#
# RUN is grain:months:phases, e.g. block:23:admission,budget. Without RUNs:
# block 1 month (admission), row 1 month (admission), block 23 months
# (admission and the budget sweeps). OUTCOME_GRID (absolute Outcome facts)
# adds the Outcome-binding sweep to a budget run, RELEASE_GRID the
# Release-binding one; DEPENDENCY_GRID replaces the Dependency grid (an empty
# value runs no Dependency point). Each run deletes its
# bundles and database containers; JSON records and logs stay in OUT_DIR.
set -uo pipefail
out=${1:?usage: run-pilot.sh OUT_DIR [RUN ...]}
shift
root=$(git rev-parse --show-toplevel)
bin="$out/bin"
mkdir -p "$out" "$bin"
export GOFLAGS=-buildvcs=false CGO_ENABLED=1
for target in gateway oa-demo snapshot-index snapshot-sidecar-install; do
  (cd "$root" && go build -trimpath -o "$bin/$target" "./cmd/$target") || exit 1
done
(cd "$root" && go build -o "$bin/final-v5-martload" ./evaluation/cmd/final-v5-martload) || exit 1

runs=("$@")
if [ ${#runs[@]} -eq 0 ]; then
  runs=(block:1:admission row:1:admission block:23:admission,budget)
fi
for item in "${runs[@]}"; do
  IFS=: read -r grain months phases <<<"$item"
  echo "### $(date -Is) $grain m$months $phases"
  (cd "$root" && "$bin/final-v5-martload" -months "$months" -grain "$grain" -phases "$phases" \
     -outcome-grid "${OUTCOME_GRID:-}" -release-grid "${RELEASE_GRID:-}" \
     -dependency-grid "${DEPENDENCY_GRID-0.01,0.02,0.05,0.1,0.2,0.4,0.7,1}" -bin "$bin" -out "$out" -repo "$root" -timeout "${RUN_TIMEOUT:-3h}")
done
"$bin/final-v5-martload" -table "$out" | tee "$out/tables.md"
