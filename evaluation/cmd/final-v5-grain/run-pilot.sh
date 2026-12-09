#!/usr/bin/env bash
# Pilot-class E1 (declared grain) sequence, arms run one after another.
#
#   evaluation/cmd/final-v5-grain/run-pilot.sh OUT_DIR [ARM ...]
#
# ARM is grain:months:width[:lifted], e.g. block:4:narrow or row:12:narrow:lifted.
# Without ARMs it runs the default sequence below. A row-grain arm without
# ":lifted" that fails on a size cap is repeated with the experiment-only
# switch. Each arm deletes its bundle and database when measured; the JSON
# records and logs stay in OUT_DIR.
set -uo pipefail
out=${1:?usage: run-pilot.sh OUT_DIR [ARM ...]}
shift
root=$(git rev-parse --show-toplevel)
bin="$out/bin"
mkdir -p "$out" "$bin"
export GOFLAGS=-buildvcs=false CGO_ENABLED=1
for target in gateway oa-demo snapshot-index snapshot-sidecar-install; do
  (cd "$root" && go build -trimpath -o "$bin/$target" "./cmd/$target") || exit 1
done
(cd "$root" && go build -o "$bin/final-v5-grain" ./evaluation/cmd/final-v5-grain) || exit 1

arms=("$@")
if [ ${#arms[@]} -eq 0 ]; then
  arms=(block:1:narrow block:4:narrow block:12:narrow block:23:narrow block:1:wide
        row:1:narrow row:1:wide row:4:narrow row:12:narrow:lifted row:23:narrow:lifted)
fi

run_arm() { # grain months width lifted
  local grain=$1 months=$2 width=$3 lifted=$4 flags=()
  [ "$lifted" = lifted ] && flags+=(-lift-caps)
  echo "### $(date -Is) arm $grain m$months $width ${lifted:-default}"
  (cd "$root" && "$bin/final-v5-grain" -months "$months" -grain "$grain" -width "$width" "${flags[@]}" \
     -bin "$bin" -out "$out" -repo "$root" -timeout "${ARM_TIMEOUT:-2h}")
}

for arm in "${arms[@]}"; do
  IFS=: read -r grain months width lifted <<<"$arm"
  run_arm "$grain" "$months" "$width" "${lifted:-}"
  record="$out/$grain-m$months-$width.json"
  if [ "$grain" = row ] && [ "${lifted:-}" != lifted ] && [ -f "$record" ] &&
     [ "$(jq -r .outcome.status "$record")" = fail ] &&
     jq -r .outcome.error "$record" | grep -qiE 'limit|boundary|outside the installer'; then
    echo "### $grain m$months $width hit a size cap; repeating with the experiment-only switch"
    run_arm "$grain" "$months" "$width" lifted
  fi
done
"$bin/final-v5-grain" -table "$out" | tee "$out/table.md"
