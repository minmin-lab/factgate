#!/usr/bin/env bash
# P10-R2: after a formal campaign seals, verify it independently (jq over the
# retained bytes, not self-reports) and switch the publication pointer.
# Mirrors the checks recorded for formal-v113-publication-03 (ledger P9H-03-SEALED).
#   seal-and-register-formal.sh <campaign-id>            # verify only
#   LAUNCHED_AT=<UTC from the launch: line> CAMPAIGN_HOST='<host description>' \
#     seal-and-register-formal.sh <campaign-id> --register # verify, then switch the pointer
# --register needs LAUNCHED_AT and CAMPAIGN_HOST: campaign-evidence.json carries
# neither, and the pointer must not keep the previous campaign's values.
#
# NOTE (ledger P9H-03-SEALED): write no jq predicate before checking the actual
# schema with `head -1 | jq keys` — two earlier verification runs produced false
# alarms because the predicate assumed fields the records do not carry
# (deployment-record has no status field; profile samples are wrapper + .sample).
set -uo pipefail
campaign="${1:?campaign id}"; mode="${2:-}"
cd "$(git -C "$(dirname "${BASH_SOURCE[0]}")" rev-parse --show-toplevel)" || exit 1
root="evaluation/final-v5-wsl2/raw/$campaign"
ev="$root/campaign-evidence.json"
fail=0
say() { printf '%s %s\n' "$(date -u +%FT%TZ)" "$*"; }
chk() { # label expected actual
  if [[ "$2" == "$3" ]]; then say "OK   $1 = $3"; else say "FAIL $1 expected $2 got $3"; fail=$((fail+1)); fi
}
[[ -f "$ev" ]] || { say "FAIL no campaign-evidence.json at $ev"; exit 1; }

# Every expected count is derived from the frozen protocol and profile registry
# at the submission commit (checked below to be HEAD) by the same function the
# planner and finalizer use; this script carries no campaign-shape literal.
shape="$(GOFLAGS=-buildvcs=false go run ./evaluation/cmd/final-v5-campaign-plan -campaign-class publication -shape)" || {
  say "FAIL cannot derive the publication campaign shape"; exit 1; }
want() { jq -r "$1" <<<"$shape"; }
say "INFO derived shape: release=$(want .contract_release) deployments=$(want .profile_deployments) records=$(want .deployment_records) profile_cells=$(want .profile_cells) non_profile_cells=$(want .non_profile_cells) total=$(want .total_cells) measured_samples=$(want .measured_samples)"

# --- campaign evidence ------------------------------------------------------
chk "status"               pass        "$(jq -r .status "$ev")"
chk "campaign_class"       publication "$(jq -r .campaign_class "$ev")"
chk "publication_eligible" true        "$(jq -r .publication_eligible "$ev")"
chk "formal_campaign"      true        "$(jq -r .formal_campaign "$ev")"
chk "campaign_id"          "$campaign" "$(jq -r .campaign_id "$ev")"
chk "profile_cells"        "$(want .profile_cells)" "$(jq -r .profile_cells "$ev")"
chk "record"               taskgate-final-v5-split-publication-campaign-v2 "$(jq -r .record "$ev")"
chk "deployment-free cells by experiment" "$(want '.non_profile_cells_by_experiment' | jq -cS .)" \
  "$(jq -cS 'reduce .deployment_free_segments[] as $s ({}; .[$s.experiment_id] += $s.cells)' "$ev")"
chk "total_cells"          "$(want .total_cells)" "$(jq -r .total_cells "$ev")"
chk "fresh_executions"     "$(want .fresh_executions)" "$(jq -r '.profile_campaign.fresh_executions' "$ev")"
chk "plan_sha256 (retained plan)" "$(jq -r .plan_sha256 "$ev")" "$(sha256sum "$root/campaign-plan.json" | cut -d' ' -f1)"
commit="$(jq -r .submission_commit "$ev")"
chk "submission_commit==HEAD" "$(git rev-parse HEAD)" "$commit"

# --- deployment records: all bound to this campaign and commit --------------
recs=$(find "$root/deployments" -name deployment-record.json | wc -l)
chk "deployment records" "$(want .deployment_records)" "$recs"
bad=$(find "$root/deployments" -name deployment-record.json -print0 | xargs -0 jq -r --arg c "$campaign" --arg k "$commit" \
  'select(.campaign_class != "publication" or .campaign_id != $c or .submission_commit != $k) | .campaign_id' | wc -l)
chk "deployment records bound (bad count)" 0 "$bad"

# --- per-sample sweep over the retained bytes -------------------------------
# Profile samples: wrapper lines carrying .sample (see the schema note above).
samples=$(find "$root/deployments" -path '*/raw/*.jsonl' -print0 | xargs -0 cat 2>/dev/null | \
  jq -s '[.[] | select(.sample != null) | .sample | select(.warmup != true)]')
echo "$samples" > /tmp/formal-samples-$campaign.json
chk "profile samples all pass"     true "$(jq -r 'all(.status == "pass")' <<<"$samples")"
chk "profile samples all eligible" true "$(jq -r 'all(.publication_eligible == true)' <<<"$samples")"
say "INFO profile measured samples = $(jq -r 'length' <<<"$samples"), distinct cells = $(jq -r '[.[].cell_id] | unique | length' <<<"$samples")"
say "INFO per-experiment buckets:"; jq -r 'group_by(.experiment_id)[] | "       \(.[0].experiment_id) \(length)"' <<<"$samples"
chk "profile measured samples" "$(want .profile_measured_samples)" "$(jq -r 'length' <<<"$samples")"
chk "profile distinct cells"   "$(want .profile_cells)" "$(jq -r '[.[].cell_id] | unique | length' <<<"$samples")"

# --- non-deployment segment --------------------------------------------------
execs=$(find "$root" -maxdepth 3 -name 'execution-*.json' | wc -l)
chk "non-deployment executions" "$(want .deployment_free_executions)" "$execs"
badx=$(find "$root" -maxdepth 3 -name 'execution-*.json' -print0 | xargs -0 jq -r 'select(.status != "pass" and .status != "pass_with_warmup_failures") | .status' 2>/dev/null | wc -l)
chk "non-deployment executions all pass (bad count)" 0 "$badx"

# --- warmups: recorded and counted, never judged (AMENDMENT-v1.14, 2026-12-02) ---
profile_warmups=$(find "$root/deployments" -path '*/raw/*.jsonl' -print0 | xargs -0 cat 2>/dev/null | \
  jq -s '[.[] | select(.sample != null) | .sample | select(.warmup == true)] | {total: length, failed: (map(select(.status != "pass")) | length)}')
nonprofile_warmups=$(find "$root/non-profile" -path '*/raw/execution-*.jsonl' -print0 | xargs -0 cat 2>/dev/null | \
  jq -s '[.[] | select(.warmup == true)] | {total: length, failed: (map(select(.status != "pass")) | length)}')
say "INFO warmups (recorded, not judged): profile $(jq -c . <<<"$profile_warmups") deployment-free $(jq -c . <<<"$nonprofile_warmups")"
proof_warmup_failed=$(find "$root" -maxdepth 3 -name 'execution-*.json' -print0 | xargs -0 jq -s '[.[].warmup_failed // 0] | add // 0')
chk "execution proofs' warmup_failed equals the retained raw" "$(jq -r .failed <<<"$nonprofile_warmups")" "$proof_warmup_failed"

# --- deployment-free re-run (at most one; AMENDMENT-v1.14, 2026-12-02) ------
if [[ -e "$root/deployment-free-rerun.json" || -e "$root/deployment-free-attempts" ]]; then
  chk "deployment-free re-run recorded in the sealed record" "$(jq -r .rerun_id "$root/deployment-free-rerun.json")" \
    "$(jq -r '.deployment_free_rerun.rerun_id // "absent"' "$ev")"
  chk "re-run kept profile deployments" "$(want .deployment_records)" "$(jq -r '.deployment_free_rerun.kept_profile_deployments' "$ev")"
  chk "retained failed attempt manifest" "$(jq -r .deployment_free_rerun.failed_attempt_manifest_sha256 "$ev")" \
    "$(sha256sum "$root/deployment-free-attempts/attempt-1.sha256" | cut -d' ' -f1)"
  attempt_verify="$(cd "$root/deployment-free-attempts/attempt-1" && sha256sum --quiet -c ../attempt-1.sha256 >/dev/null 2>&1 && echo intact || echo changed)"
  chk "retained failed attempt bytes" intact "$attempt_verify"
  say "INFO the deployment-free half was re-run once: $(jq -r .deployment_free_rerun.reason "$ev")"
  say "INFO the paper's protocol description must state this re-run (AMENDMENT-v1.14)"
else
  chk "no deployment-free re-run recorded" absent "$(jq -r '.deployment_free_rerun.rerun_id // "absent"' "$ev")"
fi

digest="$(sha256sum "$ev" | cut -d' ' -f1)"
say "INFO campaign-evidence sha256 = $digest ($(stat -c %s "$ev") bytes)"
if (( fail )); then say "VERIFY_FAIL checks_failed=$fail"; exit 1; fi
say "VERIFY_PASS all checks green"

[[ "$mode" == "--register" ]] || { say "INFO verify-only; rerun with --register to switch the pointer"; exit 0; }
[[ "${LAUNCHED_AT:-}" =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$ && -n "${CAMPAIGN_HOST:-}" ]] || {
  say "FAIL --register needs LAUNCHED_AT (UTC, e.g. 2026-12-03T01:00:00Z) and CAMPAIGN_HOST"; exit 2; }
sealed_at="$(date -u -r "$ev" +%FT%TZ)"
python3 - "$campaign" "$digest" "$commit" "$recs" "$(want .contract_release)" "$LAUNCHED_AT" "$sealed_at" "$CAMPAIGN_HOST" <<'PY'
import json,sys,pathlib
campaign,digest,commit,records,release,launched,sealed,host=sys.argv[1:9]
p=pathlib.Path('evaluation/final-v5-wsl2/publication-evidence-v1.json'); text=p.read_text(); d=json.loads(text)
# keep the file's own indentation so the diff shows only the switched fields
second=text.split("\n",2)[1] if "\n" in text else ""
indent=len(second)-len(second.lstrip(" ")) or 2
ev=json.loads(pathlib.Path(f'evaluation/final-v5-wsl2/raw/{campaign}/campaign-evidence.json').read_text())
c=d['campaign']; old=dict(c)
c.update({"id":campaign,"path":f"evaluation/final-v5-wsl2/raw/{campaign}","campaign_evidence_sha256":digest,
          "submission_commit":commit,
          # campaign-evidence.json carries neither the record count nor the
          # release; without these two lines a larger campaign would keep the
          # previous pointer's values and the macro pipeline would refuse it.
          "deployments":int(records),"contract_release":release,
          # launch time, seal time and host belong to this campaign, never the
          # previous pointer's (the v1.13 values would otherwise survive).
          "launched_at":launched,"sealed_at":sealed,"host":host})
for k in ("deployments","profile_cells","scale_non_profile_cells","compiler_non_profile_cells","total_cells","launched_at","sealed_at","contract_release"):
    if k in ev: c[k]=ev[k]
# a re-run of the deployment-free half is carried into the pointer, never dropped
c.pop("deployment_free_rerun", None)
if ev.get("deployment_free_rerun"): c["deployment_free_rerun"]=ev["deployment_free_rerun"]
p.write_text(json.dumps(d,indent=indent,ensure_ascii=False)+"\n")
print("pointer switched:", old.get('id'), "->", campaign)
PY
say "REGISTERED pointer now names $campaign"
