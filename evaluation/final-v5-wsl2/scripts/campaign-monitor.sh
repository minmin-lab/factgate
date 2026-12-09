#!/usr/bin/env bash
# Host-side monitor for a long formal or pilot campaign. It runs on the WSL
# host itself (started detached by the launcher), so an SSH outage of the
# controller loses nothing: a periodic check is one short read of
#   ~/logs/<campaign>.monitor          (latest status, one block)
#   ~/logs/<campaign>.monitor.log      (one line per interval)
#   ~/logs/<campaign>.ALARM            (present only while something is wrong)
#
# Progress is the newest modification time of any retained file under the
# campaign's raw directory (the runner writes every sample as it is measured),
# so a hung adapter, a stuck Compose job or a dead runner shows as a growing
# "progress age". The alarm threshold depends on the stage the launcher log
# last reported, from the stage times measured on this host (2026-12-01/02):
# snapshot indexes with scale-e7 ~21-26 min, a throughput round < 1 min,
# exposure-scale/provsql samples a few minutes, a grain row-grain arm build up
# to ~90 min. It also checks the host clock every interval (clock-check.py).
# It never touches the campaign: read-only except its own files.
#
#   campaign-monitor.sh <campaign-id> [launcher-log] [interval-seconds]
set -uo pipefail
campaign="${1:?campaign id}"
launcher_log="${2:-$HOME/logs/$campaign.out}"
interval="${3:-60}"
repo="$(git -C "$(dirname "${BASH_SOURCE[0]}")" rev-parse --show-toplevel)"
raw="$repo/evaluation/final-v5-wsl2/raw/$campaign"
status="$HOME/logs/$campaign.monitor"
history="$HOME/logs/$campaign.monitor.log"
alarm="$HOME/logs/$campaign.ALARM"
mirror_log="$HOME/logs/nas-mirror-$campaign.log"
clock_state="$HOME/logs/$campaign.clock-state"
clock_log="$HOME/logs/$campaign.clock.log"
# MONITOR_CLOCK_CHECK replaces the checker in tests only.
if [[ -n "${MONITOR_CLOCK_CHECK:-}" ]]; then clock_check=("$MONITOR_CLOCK_CHECK")
else clock_check=(python3 "$repo/evaluation/final-v5-wsl2/scripts/clock-check.py"); fi
min_free_gib="${MONITOR_MIN_FREE_GIB:-100}"
min_avail_gib="${MONITOR_MIN_AVAILABLE_GIB:-8}"

# stage_threshold_minutes STAGE-LINE: how long the campaign may write nothing.
stage_threshold_minutes() {
  case "$1" in
    *"snapshot_indexes"*"scale_e7=true"*) echo 60 ;;
    *"snapshot_indexes"*) echo 30 ;;
    *"formal_gateway_build"*|*"plan="*) echo 30 ;;
    *"nonprofile_execution"*|*"nonprofile_segment"*) echo 150 ;;
    *) echo 45 ;;
  esac
}

while true; do
  now="$(date +%s)"
  problems=()
  last_stage="$(grep -E '^P[0-9A-Z]+-STAGE:|^launch:' "$launcher_log" 2>/dev/null | tail -1)"
  finished="$(grep -E '^FORMAL_EXIT=|^PILOT_EXIT=' "$launcher_log" 2>/dev/null | tail -1)"
  deployments_started="$(grep -c 'P30-STAGE: deployment_start=' "$launcher_log" 2>/dev/null)"
  deployments_done="$(grep -c 'P30-STAGE: deployment_cleanup=pass' "$launcher_log" 2>/dev/null)"
  nonprofile_done="$(grep -c 'P62B-STAGE: nonprofile_execution' "$launcher_log" 2>/dev/null)"
  current="$(grep -o 'deployment_start=[^ ]*' "$launcher_log" 2>/dev/null | tail -1 | cut -d= -f2)"
  planned="$(jq '[.deployments | length] | .[0]' "$raw/campaign-plan.json" 2>/dev/null || echo '?')"
  newest=0
  if [[ -d "$raw" ]]; then
    newest="$(find "$raw" -type f -not -path '*/snapshot-index-artifacts-full/*' -not -path '*/profile-artifacts/*' \
      -printf '%T@\n' 2>/dev/null | sort -n | tail -1 | cut -d. -f1)"
    newest="${newest:-0}"
  fi
  age_min=$(( newest > 0 ? (now - newest) / 60 : -1 ))
  threshold="$(stage_threshold_minutes "$last_stage")"
  # After the last profile deployment the deployment-free segments run; a
  # grain row-grain arm can write nothing for ~90 min.
  if [[ "$planned" =~ ^[0-9]+$ ]] && ((planned > 0 && deployments_done >= 3 * planned)); then threshold=150; fi
  free_gib="$(df -BG --output=avail / | tail -1 | tr -dc 0-9)"
  avail_gib="$(free -g | awk '/^Mem:/{print $7}')"
  launcher_alive=no
  pgrep -f "run-profile-campaign.sh" >/dev/null && launcher_alive=yes
  if [[ -z "$finished" ]]; then
    ((age_min >= 0 && age_min > threshold)) && problems+=("no retained file written for ${age_min} min (stage threshold ${threshold} min)")
    [[ "$launcher_alive" == yes ]] || problems+=("runner process is gone but the launcher log has no exit line")
  elif [[ "$finished" != *"EXIT=0 "* && "$finished" != *"EXIT=0" ]]; then
    problems+=("campaign ended: $finished")
  fi
  ((free_gib < min_free_gib)) && problems+=("free disk ${free_gib} GiB < ${min_free_gib} GiB")
  ((avail_gib < min_avail_gib)) && problems+=("available memory ${avail_gib} GiB < ${min_avail_gib} GiB")
  # Host clock, once per interval: kernel tick, systemd-timesyncd, the
  # CLOCK_MONOTONIC/RAW ratio since the previous sample and any backward wall
  # clock step (2026-12-03: a moved tick and timesyncd's backward steps made the
  # Gateway refuse settlements). Every sample goes to <campaign>.clock.log.
  if clock_line="$("${clock_check[@]}" --monitor-state "$clock_state" 2>&1)"; then
    clock_status=ok
  else
    clock_status=alarm
    problems+=("host clock: $(jq -r '(.problems // []) | join("; ")' <<<"$clock_line" 2>/dev/null || echo "$clock_line")")
  fi
  echo "$clock_line" >>"$clock_log"
  mirror_last="$(tail -1 "$mirror_log" 2>/dev/null | cut -c1-160)"
  grep -q 'MIRROR_VERIFY_FAILED\|MIRROR_RSYNC_FAILED' "$mirror_log" 2>/dev/null && problems+=("evidence mirror reported a failure")
  {
    echo "time=$(date -u +%FT%TZ) campaign=$campaign"
    echo "finished=${finished:-no} launcher_alive=$launcher_alive"
    echo "deployments started=$deployments_started done=$deployments_done planned_per_repetition=$planned current=${current:-none}"
    echo "nonprofile_executions_done=$nonprofile_done"
    echo "last_stage=${last_stage:0:200}"
    echo "progress_age_min=$age_min threshold_min=$threshold"
    echo "disk_free_gib=$free_gib mem_available_gib=$avail_gib"
    echo "clock=$clock_status $(jq -c '{tick,timesyncd,mono_raw_ratio,wall_backstep_s}' <<<"$clock_line" 2>/dev/null)"
    echo "mirror_last=${mirror_last}"
    if ((${#problems[@]})); then printf 'ALARM %s\n' "${problems[@]}"; else echo "ok"; fi
  } >"$status.tmp" && mv "$status.tmp" "$status"
  echo "$(date -u +%FT%TZ) started=$deployments_started done=$deployments_done np=$nonprofile_done age=${age_min}m thr=${threshold}m free=${free_gib}G avail=${avail_gib}G alarms=${#problems[@]}" >>"$history"
  if ((${#problems[@]})); then
    printf '%s %s\n' "$(date -u +%FT%TZ)" "${problems[@]}" >"$alarm"
  else
    rm -f "$alarm"
  fi
  [[ -n "$finished" ]] && break
  sleep "$interval"
done
