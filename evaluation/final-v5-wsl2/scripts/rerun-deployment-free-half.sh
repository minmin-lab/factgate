#!/usr/bin/env bash
# The one permitted re-run of a formal campaign's deployment-free half
# (AMENDMENT-v1.14, author decision 2026-12-02), turning the P9H-03 / v113-05
# precedent (33 profile deployments kept, deployment-free segments re-run by a
# replica script, then sealed and registered) into a gated script:
#
#   DEPLOYMENT_FREE_RERUN_REASON='<segment>: <group and sample>' \
#   TASKGATE_DATASET_BINDINGS=<the campaign's binding> \
#     evaluation/final-v5-wsl2/scripts/rerun-deployment-free-half.sh <campaign-id>
#
# It refuses unless all of these hold, each checked, none assumed:
#   - exactly one argument and no segment selection: the whole half re-runs,
#     never one segment or cell picked after seeing results;
#   - the campaign is not sealed, and has not been re-run before (at most one
#     re-run; a second failure ends the campaign and needs a new campaign id);
#   - the failed half exists and some execution of it is recorded `fail`, and
#     the reason names one of those segments;
#   - every planned profile deployment record is present, publication-bound and
#     passes the split's own profile validation (no profile failure is ever
#     re-run: a failure inside a profile deployment stops the campaign);
#   - the same sealed tree: HEAD == the records' submission commit, a clean
#     worktree, a named branch equal to origin/<branch>;
#   - the same plan: a freshly derived -require-ready plan is byte-identical to
#     the retained one;
#   - the same binding (file SHA-256 equal to the formal build's, still valid)
#     and the same sealed adapter binary (its build record's digest), and the
#     pinned deployment-free PostgreSQL image present locally.
# Then it moves the failed half, unchanged, to deployment-free-attempts/attempt-1
# with a sha256 manifest, writes deployment-free-rerun.json (reason, the kept
# record digests, the attempt manifest digest), and executes the launcher's own
# deployment-free section -- the lines between the markers in
# run-profile-campaign.sh, not a replica -- which ends with the split. The
# split refuses a re-run record that does not match the campaign, and the seal
# script reports it. Final line: RERUN_EXIT=<rc> is printed by the caller's
# wrapper; this script exits non-zero on any refusal.
set -euo pipefail
refuse() { echo "rerun-deployment-free-half: $*" >&2; exit 2; }
(( $# == 1 )) || refuse "usage: rerun-deployment-free-half.sh <campaign-id> (the whole deployment-free half; no segment argument)"
campaign="$1"
[[ "$campaign" =~ ^[A-Za-z0-9._-]+$ ]] || refuse "invalid campaign id"
[[ -z "${TASKGATE_NONPROFILE_SEGMENTS:-}" ]] || refuse "a segment selection is not a re-run of the deployment-free half"
reason="${DEPLOYMENT_FREE_RERUN_REASON:-}"
[[ -n "$reason" ]] || refuse "DEPLOYMENT_FREE_RERUN_REASON ('<segment>: <group and sample>') is required"
: "${TASKGATE_DATASET_BINDINGS:?TASKGATE_DATASET_BINDINGS is required}"
for command in docker git go jq sha256sum; do command -v "$command" >/dev/null || refuse "$command is required"; done

repo="$(git -C "$(dirname "${BASH_SOURCE[0]}")" rev-parse --show-toplevel)"
cd "$repo"
campaign_root="$repo/evaluation/final-v5-wsl2/raw/$campaign"
plan="$campaign_root/campaign-plan.json"
manifest="$campaign_root/campaign-evidence.json"
[[ -d "$campaign_root" && -f "$plan" ]] || refuse "no campaign root with a retained plan at $campaign_root"
[[ ! -e "$manifest" ]] || refuse "the campaign is already finalized; a finalized campaign is never re-run"
[[ ! -e "$campaign_root/deployment-free-rerun.json" && ! -e "$campaign_root/deployment-free-attempts" ]] ||
  refuse "the deployment-free half was already re-run once; a second failure ends the campaign (new campaign id)"
[[ -d "$campaign_root/non-profile" ]] || refuse "there is no deployment-free half to re-run"
# A failed group: an execution recorded `fail` by the launcher, or a segment
# whose group summary the split's finalizer wrote as `fail`.
failed_list="$( { find "$campaign_root/non-profile" -mindepth 2 -maxdepth 2 -name 'execution-*.json' -print0 |
    xargs -0 -r jq -r 'select(.status == "fail") | .group'
  find "$campaign_root/non-profile" -mindepth 3 -maxdepth 3 -path '*/generated/summary.json' -print0 |
    xargs -0 -r -I{} sh -c 'jq -e ".status == \"fail\"" "$1" >/dev/null && basename "$(dirname "$(dirname "$1")")"' _ {}
  } | sort -u)"
[[ -n "$failed_list" ]] || refuse "no group of the deployment-free half is recorded as failed"
reason_segment="${reason%%:*}"
reason_known=0
while read -r failed_segment; do [[ "$failed_segment" == "$reason_segment" ]] && reason_known=1; done <<<"$failed_list"
(( reason_known )) || refuse "the reason must start with a failed segment ($(tr '\n' ' ' <<<"$failed_list")), got '$reason_segment'"

# The same sealed tree.
[[ -z "$(git status --porcelain=v1 --untracked-files=all)" ]] || refuse "the worktree is not clean"
branch="$(git rev-parse --abbrev-ref HEAD)"
[[ "$branch" != HEAD ]] || refuse "HEAD is detached"
git fetch -q origin "$branch"
[[ "$(git rev-parse HEAD)" == "$(git rev-parse "refs/remotes/origin/$branch")" ]] || refuse "HEAD differs from origin/$branch"

# The same sealed tree: every retained deployment record names one submission
# commit, and it is HEAD.
records_commit="$(find "$campaign_root/deployments" -mindepth 3 -maxdepth 3 -name deployment-record.json -print0 |
  xargs -0 -r jq -r .submission_commit | sort -u)"
[[ -n "$records_commit" && "$(wc -l <<<"$records_commit")" == 1 ]] ||
  refuse "the retained deployment records do not name one submission commit"
[[ "$(git rev-parse HEAD)" == "$records_commit" ]] ||
  refuse "HEAD $(git rev-parse --short HEAD) is not the campaign's submission commit ${records_commit:0:12}; a re-run never mixes trees"
TASKGATE_SUBMISSION_COMMIT="$records_commit"

# The same binding and the same sealed adapter.
dataset_binding="$(realpath "$TASKGATE_DATASET_BINDINGS")"
[[ -f "$dataset_binding" && ! -L "$TASKGATE_DATASET_BINDINGS" && "$(stat -c %a "$dataset_binding")" == 600 ]] ||
  refuse "the binding file is missing, a symlink or not mode 600"
binding_file_sha="$(sha256sum "$dataset_binding" | awk '{print $1}')"
[[ "$binding_file_sha" == "$(jq -r .dataset_binding_sha256 "$campaign_root/source/formal-gateway-build.json")" ]] ||
  refuse "the binding differs from the one the campaign's formal build was bound to; a re-run never mixes bindings"
adapter="$campaign_root/source/final-v5-adapter"
adapter_manifest="$campaign_root/source/final-v5-adapter.build.json"
adapter_sha="$(sha256sum "$adapter" | awk '{print $1}')"
[[ "$adapter_sha" == "$(jq -r .binary_sha256 "$adapter_manifest")" &&
   "$(jq -r .submission_commit "$adapter_manifest")" == "$TASKGATE_SUBMISSION_COMMIT" ]] ||
  refuse "the sealed adapter differs from its build record"

# Every planned profile deployment present and passing (the split's own check).
half="$(GOFLAGS=-buildvcs=false go run ./evaluation/cmd/final-v5-split-publication -plan "$plan" \
  -root "$campaign_root" -validate-profile-half)" || refuse "the profile half does not pass the split's validation"
[[ "$(jq -r .campaign_id <<<"$half")" == "$campaign" &&
   "$(jq -r .submission_commit <<<"$half")" == "$TASKGATE_SUBMISSION_COMMIT" ]] ||
  refuse "the validated profile records name another campaign or commit"

# The same plan.
fresh_plan="$(mktemp)"
trap 'rm -f "$fresh_plan"' EXIT
GOFLAGS=-buildvcs=false go run ./evaluation/cmd/final-v5-campaign-plan -campaign-class publication -require-ready >"$fresh_plan"
cmp -s "$fresh_plan" "$plan" || refuse "a freshly derived publication plan differs from the retained plan"
publication_shape="$(GOFLAGS=-buildvcs=false go run ./evaluation/cmd/final-v5-campaign-plan -campaign-class publication -shape)"

# The binding still validates through the sealed adapter; the backend image is present.
binding_validation="$(TASKGATE_DATASET_BINDINGS="$dataset_binding" "$adapter" --validate-binding)" ||
  refuse "the binding no longer validates"
jq -e --arg sha "$binding_file_sha" '.schema_version == 2 and .status == "valid" and .dataset_binding_sha256 == $sha' \
  <<<"$binding_validation" >/dev/null || refuse "the binding no longer validates strictly"
binding_section_sha="$(jq -er .final_v5_adapter_sha256 <<<"$binding_validation")"
docker image inspect postgres@sha256:92620daddcd947f8d5ab5ba66e848702fe443d87fed30c4cea8e389fd78dfc55 >/dev/null 2>&1 ||
  refuse "the pinned deployment-free PostgreSQL image is not present"

# Retain the failed half, unchanged, and record the re-run before it starts.
attempts="$campaign_root/deployment-free-attempts"
mkdir -m 700 "$attempts" "$attempts/attempt-1"
mv "$campaign_root/non-profile" "$attempts/attempt-1/non-profile"
printf '%s\n' "Deployment-free half of $campaign that failed and was re-run once (AMENDMENT-v1.14)." \
  "Retained in full; not the sealed deployment-free evidence. Reason: $reason" \
  >"$attempts/attempt-1/ATTEMPT-NOT-USED-BY-SEAL"
chmod 600 "$attempts/attempt-1/ATTEMPT-NOT-USED-BY-SEAL"
(cd "$attempts/attempt-1" && find . -type f -print0 | sort -z | xargs -0 sha256sum) >"$attempts/attempt-1.sha256"
chmod 600 "$attempts/attempt-1.sha256"
jq -n --arg campaign "$campaign" --arg reason "$reason" --arg commit "$TASKGATE_SUBMISSION_COMMIT" \
  --arg plan_sha256 "$(jq -r .plan_sha256 <<<"$half")" --arg binding "$binding_file_sha" --arg adapter "$adapter_sha" \
  --argjson kept "$(jq -c .record_sha256 <<<"$half")" --argjson records "$(jq .records <<<"$half")" \
  --arg manifest_sha "$(sha256sum "$attempts/attempt-1.sha256" | awk '{print $1}')" \
  --arg prepared_at "$(date -u +%FT%TZ)" \
  '{schema_version:1,record:"taskgate-final-v5-deployment-free-rerun-v1",rerun_id:($campaign+"/deployment-free-rerun-1"),
    of:$campaign,reason:$reason,submission_commit:$commit,plan_sha256:$plan_sha256,binding_file_sha256:$binding,
    adapter_sha256:$adapter,kept_profile_deployments:$records,kept_record_sha256:$kept,
    failed_attempt:"deployment-free-attempts/attempt-1",failed_attempt_manifest_sha256:$manifest_sha,
    prepared_at:$prepared_at}' >"$campaign_root/deployment-free-rerun.json"
chmod 600 "$campaign_root/deployment-free-rerun.json"
echo "P62B-STAGE: deployment_free_rerun=start campaign=$campaign kept_profile_deployments=$(jq .records <<<"$half") reason=$reason"

# Execute the launcher's own deployment-free section.
launcher="$repo/evaluation/final-v5-wsl2/scripts/run-profile-campaign.sh"
section="$(sed -n '/^  # >>> deployment-free half/,/^  # <<< deployment-free half/p' "$launcher")"
[[ -n "$section" && "$(grep -c '^  # >>> deployment-free half' "$launcher")" == 1 &&
   "$(grep -c '^  # <<< deployment-free half' "$launcher")" == 1 ]] || refuse "the launcher's deployment-free section markers are missing"
# shellcheck source=deployment-free-lib.sh
source "$repo/evaluation/final-v5-wsl2/scripts/deployment-free-lib.sh"
export TASKGATE_CAMPAIGN_ID="$campaign" TASKGATE_SUBMISSION_COMMIT TASKGATE_EXPERIMENT_CLASS=publication
export TASKGATE_DATASET_BINDINGS="$dataset_binding"
current_nonprofile_container=""
trap 'rm -f "$fresh_plan"; deployment_free_cleanup_backend' EXIT
eval "$section"
echo "P62B-STAGE: deployment_free_rerun=pass campaign=$campaign evidence=$manifest"
