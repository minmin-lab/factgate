#!/usr/bin/env bash

# taskgate_evidence_mirror_root prints the directory that receives the
# off-volume evidence mirror (nas-mirror-watch.sh copies each finished
# deployment to <root>/<campaign-id> and sha256-verifies the copy there).
#
# The mirror is a durability copy only. It is not part of the evidence chain:
# sealing, finalization and seal-and-register-formal.sh read the local raw/
# tree and never the mirror.
#
# TASKGATE_EVIDENCE_MIRROR names the root. Unset, the v1.13 default
# /mnt/ctg-pto-dev/factgate-evidence is used only when that NAS share is
# mounted and the directory exists; otherwise the caller must choose one.
taskgate_evidence_mirror_root() {
  local root="${TASKGATE_EVIDENCE_MIRROR:-}" probe
  if [[ -z "$root" ]]; then
    if mountpoint -q /mnt/ctg-pto-dev 2>/dev/null && [[ -d /mnt/ctg-pto-dev/factgate-evidence ]]; then
      root=/mnt/ctg-pto-dev/factgate-evidence
    else
      echo "evidence mirror: TASKGATE_EVIDENCE_MIRROR is not set and the default /mnt/ctg-pto-dev/factgate-evidence is not mounted; set TASKGATE_EVIDENCE_MIRROR to an existing writable directory off the WSL volume" >&2
      return 2
    fi
  fi
  [[ "$root" == /* && -d "$root" && ! -L "$root" ]] || {
    echo "evidence mirror: TASKGATE_EVIDENCE_MIRROR=$root is not an existing absolute directory" >&2
    return 2
  }
  probe="$(mktemp "$root/.taskgate-mirror-probe.XXXXXX" 2>/dev/null)" || {
    echo "evidence mirror: TASKGATE_EVIDENCE_MIRROR=$root is not writable" >&2
    return 2
  }
  rm -f "$probe"
  printf '%s\n' "$root"
}

if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  echo "evidence-mirror.sh must be sourced" >&2
  exit 2
fi
