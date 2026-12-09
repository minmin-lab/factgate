#!/usr/bin/env bash
# Execute the exact deployment-free publication subcampaign (every segment
# the derived plan lists) as a non-publication pilot. Measurement still goes through the P62b runners,
# adapter, frozen workload selection, and experiment finalizer.
set -euo pipefail
umask 077

: "${TASKGATE_CAMPAIGN_ID:?TASKGATE_CAMPAIGN_ID is required}"
: "${TASKGATE_SUBMISSION_COMMIT:?TASKGATE_SUBMISSION_COMMIT is required}"
[[ "$TASKGATE_CAMPAIGN_ID" =~ ^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$ ]] || {
  echo "campaign ID must be path-safe" >&2; exit 2; }
[[ "$TASKGATE_SUBMISSION_COMMIT" =~ ^[0-9a-f]{40}$ ]] || {
  echo "submission commit must be a full SHA" >&2; exit 2; }

for command in docker git go jq realpath sha256sum install tee; do
  command -v "$command" >/dev/null || { echo "$command is required" >&2; exit 2; }
done

repo="$(git rev-parse --show-toplevel)"
cd "$repo"
[[ "$(git rev-parse HEAD)" == "$TASKGATE_SUBMISSION_COMMIT" ]] || {
  echo "checkout differs from the declared pilot baseline commit" >&2; exit 2; }
# The private Dataset Binding is a precondition only of a selected segment
# whose adapter branch reads it (binding kind in the segment table below);
# it is checked once the selection is known.
dataset_binding_input="${TASKGATE_DATASET_BINDINGS:-}"
dataset_binding=""
if [[ -n "$dataset_binding_input" ]]; then
  [[ -f "$dataset_binding_input" && ! -L "$dataset_binding_input" ]] || {
    echo "private Dataset Binding is missing or unsafe" >&2; exit 2; }
  dataset_binding="$(realpath "$dataset_binding_input")"
fi

# The segment table and the whole per-execution path are the publication
# launcher's own (deployment-free-lib.sh); only the class differs.
# shellcheck source=deployment-free-lib.sh
source "$repo/evaluation/final-v5-wsl2/scripts/deployment-free-lib.sh"

campaign_root="$repo/evaluation/final-v5-wsl2/raw/$TASKGATE_CAMPAIGN_ID"
[[ ! -e "$campaign_root" ]] || { echo "refusing to overwrite $campaign_root" >&2; exit 2; }
mkdir -m 700 -p "$campaign_root/source" "$campaign_root/non-profile"
run_log="$campaign_root/run.log"
exec > >(tee -a "$run_log") 2>&1

plan="$campaign_root/campaign-plan.json"
GOFLAGS=-buildvcs=false go run ./evaluation/cmd/final-v5-campaign-plan \
  -campaign-class publication -require-ready >"$plan"
chmod 600 "$plan"
GOFLAGS=-buildvcs=false go run ./evaluation/cmd/final-v5-split-publication \
  -plan "$plan" -validate-plan
# The smoke closes the deployment-free part of the validated publication plan;
# its counts come from that plan, not from literals. TASKGATE_NONPROFILE_SEGMENTS
# (comma-separated segment IDs of that plan) runs a subset instead; the record
# then names the subset and calls the closure partial.
mapfile -t planned_segment_ids < <(jq -er '.non_profile_campaigns[].id' "$plan")
if [[ -n "${TASKGATE_NONPROFILE_SEGMENTS:-}" ]]; then
  IFS=, read -r -a nonprofile_ids <<<"$TASKGATE_NONPROFILE_SEGMENTS"
  [[ "${#nonprofile_ids[@]}" -gt 0 ]] || { echo "TASKGATE_NONPROFILE_SEGMENTS names no segment" >&2; exit 2; }
  [[ "$(printf '%s\n' "${nonprofile_ids[@]}" | sort | uniq -d)" == "" ]] || {
    echo "TASKGATE_NONPROFILE_SEGMENTS repeats a segment" >&2; exit 2; }
  for nonprofile_id in "${nonprofile_ids[@]}"; do
    printf '%s\n' "${planned_segment_ids[@]}" | grep -qxF -- "$nonprofile_id" || {
      echo "TASKGATE_NONPROFILE_SEGMENTS names $nonprofile_id, which the plan does not list" >&2; exit 2; }
  done
else
  nonprofile_ids=("${planned_segment_ids[@]}")
fi
selected_segments="$(printf '%s\n' "${nonprofile_ids[@]}" | jq -Rsc 'split("\n") | map(select(length > 0))')"
if [[ "${#nonprofile_ids[@]}" == "${#planned_segment_ids[@]}" ]]; then
  deployment_free_closure=complete
else
  deployment_free_closure=partial
fi
nonprofile_groups="$(jq -c --argjson selected "$selected_segments" '[.non_profile_campaigns[] |
  select(.id as $id | $selected | index($id)) | {id, cells: (.cells | length)}] | sort_by(.id)' "$plan")"
nonprofile_cells="$(jq -er 'map(.cells) | add' <<<"$nonprofile_groups")"
# A segment runs the campaign's fresh executions unless its contract
# overrides them (v1.14: mutation runs once); the record keeps the campaign's.
nonprofile_fresh_executions="$(jq -er --argjson selected "$selected_segments" '[.non_profile_campaigns[] |
  select(.id as $id | $selected | index($id)) | .fresh_executions] | max' "$plan")"
binding_required=false
for nonprofile_id in "${nonprofile_ids[@]}"; do
  nonprofile_spec="$(deployment_free_segment_spec "$nonprofile_id")" || exit 1
  read -r _ _ nonprofile_binding_kind _ <<<"$nonprofile_spec"
  if [[ "$nonprofile_binding_kind" == binding ]]; then
    binding_required=true
    [[ -n "$dataset_binding" ]] || {
      echo "segment $nonprofile_id reads the private Dataset Binding: TASKGATE_DATASET_BINDINGS is required" >&2; exit 2; }
  fi
done
if [[ "$binding_required" == false && -n "$dataset_binding" ]]; then
  echo "no selected segment reads the private Dataset Binding; the supplied one is not consumed" >&2
  dataset_binding=""
fi

# Bind the executed working bytes independently of the pilot's baseline commit.
# The final task commit may append the observed ledger row after this run; only
# executable/config/protocol inputs belong in this manifest.
source_paths="$campaign_root/source/source-paths.txt"
{
  git ls-files '*.go' go.mod go.sum
  printf '%s\n' \
    evaluation/final-v5-wsl2/scripts/run-nonprofile-smoke.sh \
    evaluation/final-v5-wsl2/scripts/deployment-free-lib.sh \
    evaluation/final-v5-wsl2/config/scale.example.json \
    evaluation/final-v5-wsl2/config/compiler-scale.example.json \
    evaluation/final-v5-wsl2/config/naiveledger.publication.json \
    evaluation/final-v5-wsl2/config/grain.publication.json \
    evaluation/final-v5-wsl2/config/mutation.publication.json \
    evaluation/final-v5-wsl2/config/martload.publication.json \
    db/init/08-final-v5-compiler-fixture.sql \
    evaluation/final-v5-wsl2/protocol/protocol-v1.yaml \
    evaluation/final-v5-wsl2/protocol/workloads-v1.yaml \
    evaluation/final-v5-wsl2/protocol/acceptance-rules-v1.yaml \
    evaluation/final-v5-wsl2/protocol/statistics-v1.yaml
} | sort -u >"$source_paths"
while IFS= read -r path; do
  [[ -f "$path" && ! -L "$path" ]] || { echo "source input is missing or unsafe: $path" >&2; exit 2; }
done <"$source_paths"
source_listing="$campaign_root/source/source-files.sha256"
while IFS= read -r path; do
  printf '%s  %s\n' "$(sha256sum "$path" | awk '{print $1}')" "$path"
done <"$source_paths" >"$source_listing"
source_sha="$(sha256sum "$source_listing" | awk '{print $1}')"
git status --porcelain=v1 --untracked-files=all >"$campaign_root/source/git-status.txt"
chmod 600 "$source_paths" "$source_listing" "$campaign_root/source/git-status.txt"

adapter="$campaign_root/source/final-v5-adapter"
GOFLAGS=-buildvcs=false go build -buildvcs=false -trimpath -o "$adapter" ./evaluation/cmd/final-v5-adapter
chmod 700 "$adapter"
adapter_sha="$(sha256sum "$adapter" | awk '{print $1}')"
adapter_manifest="$campaign_root/source/final-v5-adapter.build.json"
jq -n --arg baseline_commit "$TASKGATE_SUBMISSION_COMMIT" --arg source_sha256 "$source_sha" \
  --arg binary_sha256 "$adapter_sha" --arg go_version "$(go version)" \
  --arg build_command "go build -buildvcs=false -trimpath -o final-v5-adapter ./evaluation/cmd/final-v5-adapter" \
  --rawfile source_files "$source_listing" \
  '{schema_version:1,baseline_commit:$baseline_commit,source_sha256:$source_sha256,
    binary_sha256:$binary_sha256,go_version:$go_version,build_command:$build_command,
    source_files:$source_files}' >"$adapter_manifest"
chmod 600 "$adapter_manifest"

binding_file_sha=""
binding_section_sha=""
binding_validation_record_sha=""
if [[ "$binding_required" == true ]]; then
# Signing session #4 (v1.14) authorizes only this exact private binding after a source-built adapter
# reports the complete current Catalog/Dataset/section closure. Keep the
# private bytes out of the campaign tree; retain the path, exact identities,
# validator report, and the derived current_valid assertion instead.
expected_binding_sha=8eb3344cc93039d221cc45e7501417088682a6035701bc3c4022ab7a6cb41884
expected_binding_section_sha=ea8aff04db0a1ca78f4f37e15c6565ba57a8720596f86bf91e2aa4924aa182ee
expected_binding_catalog_sha=3543c219e634b5bfa1b9683dc26bba340a305ef3f7667eacfc77eec548922275
expected_binding_dataset_sha=f90239bb32ef9542089ca8f1bd7c30c7870cbe627e835698364bdb9b4dc15978
expected_binding_probe_sha=0eb905408442997de37ac810683f18c758b614a716c50758312015aeb753d314
binding_file_sha="$(sha256sum "$dataset_binding" | awk '{print $1}')"
[[ "$binding_file_sha" == "$expected_binding_sha" ]] || {
  echo "private Dataset Binding differs from the session #4 bytes" >&2; exit 2; }
binding_validator_raw="$campaign_root/source/dataset-binding.validator.json"
binding_validator_stderr="$campaign_root/source/dataset-binding.validation.stderr"
TASKGATE_DATASET_BINDINGS="$dataset_binding" "$adapter" --validate-binding \
  >"$binding_validator_raw" 2>"$binding_validator_stderr" || {
  echo "private Dataset Binding validator rejected the supplied bytes" >&2; exit 2; }
jq -e --arg file "$expected_binding_sha" --arg section "$expected_binding_section_sha" \
  --arg catalog "$expected_binding_catalog_sha" --arg dataset "$expected_binding_dataset_sha" \
  --arg probe "$expected_binding_probe_sha" '
    .schema_version == 2 and .status == "valid" and
    .dataset_binding_sha256 == $file and .final_v5_adapter_sha256 == $section and
    .catalog_sha256 == $catalog and .dataset_sha256 == $dataset and
    .dataset_probe_sha256 == $probe and .scale_cells == 12 and
    .artifact_cells == 6 and .provsql_cells == 105
  ' "$binding_validator_raw" >/dev/null || {
  echo "private Dataset Binding is valid but not current for the session #4 closure" >&2; exit 2; }
binding_section_sha="$(jq -er .final_v5_adapter_sha256 "$binding_validator_raw")"
binding_validation_record="$campaign_root/source/dataset-binding.current-validation.json"
jq -n --arg path "$dataset_binding" --arg file_sha256 "$binding_file_sha" \
  --arg section_sha256 "$binding_section_sha" \
  --slurpfile validator "$binding_validator_raw" '
  {schema_version:1,record:"taskgate-final-v5-private-binding-validation-v1",status:"pass",
   current_valid:true,private_path:$path,dataset_binding_sha256:$file_sha256,
   final_v5_adapter_sha256:$section_sha256,validator:$validator[0]}' \
  >"$binding_validation_record"
chmod 600 "$binding_validator_raw" "$binding_validation_record"
rm "$binding_validator_stderr"
binding_validation_record_sha="$(sha256sum "$binding_validation_record" | awk '{print $1}')"
echo "P63E-STAGE: binding_current_valid=pass current_valid=true binding_path=$dataset_binding binding_file_sha256=$binding_file_sha binding_section_sha256=$binding_section_sha validation_record_sha256=$binding_validation_record_sha cells=12/6/105"
fi

on_exit() {
  local status=$?
  trap - EXIT
  deployment_free_cleanup_backend || status=1
  exit "$status"
}
trap on_exit EXIT

# The adapter's stderr stays outside the evidence tree (it may carry backend
# credentials, which is why the runner suppresses it from the record), but it
# is retained here, private, so a failed sample can be explained afterwards.
nonprofile_private_diagnostics="${TASKGATE_PRIVATE_DIAGNOSTICS_DIR:-$HOME/.taskgate-private-diagnostics}/$TASKGATE_CAMPAIGN_ID"
case "$(realpath -m "$nonprofile_private_diagnostics")/" in
  "$repo"/*) echo "private diagnostics must live outside the repository" >&2; exit 2 ;;
esac
[[ ! -e "$nonprofile_private_diagnostics" ]] || { echo "refusing to reuse $nonprofile_private_diagnostics" >&2; exit 2; }
mkdir -m 700 -p "$nonprofile_private_diagnostics"
group_records="$campaign_root/group-records.jsonl"
: >"$group_records"
chmod 600 "$group_records"
for nonprofile_id in "${nonprofile_ids[@]}"; do
  deployment_free_prepare_segment pilot "$nonprofile_id"
  group_fresh_executions="$nonprofile_fresh_executions"
  for repetition in $(seq 1 "$group_fresh_executions"); do
    deployment_free_run_execution pilot "$nonprofile_id" "$repetition"
    process_replicates="$(jq -r '.process_replicates // 1' "$nonprofile_dir/config.json")"
    jq -n --arg campaign_id "$TASKGATE_CAMPAIGN_ID" --arg baseline_commit "$TASKGATE_SUBMISSION_COMMIT" \
      --arg group "$nonprofile_id" --arg execution_id "$(printf 'execution-%02d' "$repetition")" \
      --arg source_sha256 "$source_sha" --arg adapter_sha256 "$adapter_sha" \
      --arg backend "$nonprofile_backend" --arg backend_image "$nonprofile_backend_image" \
      --arg backend_system_identifier "$nonprofile_backend_system_identifier" \
      --arg binding_path "$nonprofile_binding_path" --arg binding_sha256 "$binding_file_sha" \
      --arg binding_section_sha256 "$binding_section_sha" \
      --arg binding_validation_record_sha256 "$binding_validation_record_sha" \
      --argjson repetition "$repetition" --argjson adapter_processes "$process_replicates" \
      --arg status "$nonprofile_execution_status" \
      --argjson warmup_total "$nonprofile_warmup_total" --argjson warmup_failed "$nonprofile_warmup_failed" \
      '{schema_version:1,record:"taskgate-final-v5-non-profile-execution-v1",status:$status,
        campaign_class:"pilot",pilot_kind:"nonprofile_smoke",publication_eligible:false,formal_campaign:false,
        campaign_id:$campaign_id,baseline_commit:$baseline_commit,source_sha256:$source_sha256,group:$group,
        execution_id:$execution_id,repetition:$repetition,execution_model:"deployment_free_process",
        fresh_runner_process:true,fresh_adapter_processes:$adapter_processes,state_inheritance:false,
        profile_binding:"forbidden",adapter_sha256:$adapter_sha256,backend_process:$backend,
        backend_image:$backend_image,backend_system_identifier:$backend_system_identifier,backend_cleanup:true,
        private_dataset_binding:(if $binding_path == "" then {consumed:false} else
          {consumed:true,path:$binding_path,sha256:$binding_sha256,
           section_sha256:$binding_section_sha256,current_valid:true,
           validation_record_sha256:$binding_validation_record_sha256} end),
        warmup_total:$warmup_total,warmup_failed:$warmup_failed}' \
      >"$nonprofile_dir/$(printf 'execution-%02d.json' "$repetition")"
    echo "P63E-STAGE: nonprofile_execution=$nonprofile_execution_status group=$nonprofile_id repetition=$repetition cells=$(jq 'length' "$nonprofile_dir/selected-cells.json") warmups=$nonprofile_warmup_total warmup_failed=$nonprofile_warmup_failed measured_failed=$nonprofile_measured_failed binding_consumed=$([[ -n "$nonprofile_binding_path" ]] && echo true || echo false) deployments=0"
  done

  # The finalizer exits non-zero for a failing group but still writes its
  # summary (status fail, the failing cells counted); only a missing or
  # malformed summary stops the smoke.
  GOFLAGS=-buildvcs=false go run ./evaluation/cmd/final-v5 nonprofile-finalize \
    -run-dir "$nonprofile_dir" -selected-cells "$nonprofile_dir/selected-cells.json" \
    >"$nonprofile_dir/group-summary.json" || true
  jq -e '(.status == "pass" or .status == "fail") and .campaign_class == "pilot" and .publication_eligible == false' \
    "$nonprofile_dir/group-summary.json" >/dev/null
  # SealRun is the publication-only evidence boundary. This pilot retains its
  # finalizer summary and every raw execution by digest without invoking that
  # boundary or presenting a pilot group as sealed publication evidence.
  group_summary_sha="$(sha256sum "$nonprofile_dir/group-summary.json" | awk '{print $1}')"
  raw_execution_sha256="$(
    for repetition in $(seq 1 "$group_fresh_executions"); do
      sha256sum "$nonprofile_dir/raw/$(printf 'execution-%02d.jsonl' "$repetition")" | awk '{print $1}'
    done | jq -Rsc 'split("\n") | map(select(length > 0))'
  )"
  process_replicates="$(jq -r '.process_replicates // 1' "$nonprofile_dir/config.json")"
  warmups="$(jq -r '.warmups' "$nonprofile_dir/config.json")"
  samples="$(jq -r '.samples' "$nonprofile_dir/config.json")"
  expected_n=$((group_fresh_executions * process_replicates * samples))
  jq -n --arg id "$nonprofile_id" --arg experiment "$nonprofile_experiment" \
    --arg group_summary_sha256 "$group_summary_sha" --argjson raw_execution_sha256 "$raw_execution_sha256" \
    --arg binding_path "$nonprofile_binding_path" --arg binding_sha256 "$binding_file_sha" \
    --arg binding_section_sha256 "$binding_section_sha" \
    --arg binding_validation_record_sha256 "$binding_validation_record_sha" \
    --argjson processes "$process_replicates" \
    --argjson warmups "$warmups" --argjson samples "$samples" --argjson expected_n "$expected_n" \
    --argjson fresh_executions "$group_fresh_executions" \
    --slurpfile summary "$nonprofile_dir/group-summary.json" \
    '{id:$id,experiment_id:$experiment,execution_model:"deployment_free_process",fresh_executions:$fresh_executions,
      process_replicates:$processes,warmups_per_cell_per_process:$warmups,
      measured_samples_per_cell_per_process:$samples,
      private_dataset_binding:(if $binding_path == "" then {consumed:false} else
        {consumed:true,path:$binding_path,sha256:$binding_sha256,
         section_sha256:$binding_section_sha256,current_valid:true,
         validation_record_sha256:$binding_validation_record_sha256} end),
      pilot_evidence:{group_summary_sha256:$group_summary_sha256,raw_execution_sha256:$raw_execution_sha256},
      cell_results:($summary[0].cells | to_entries | map({cell:($experiment+"/"+.key),
        result:(if .value.failed == 0 and .value.invalid == 0 and .value.n == $expected_n then "pass" else "fail" end),
        n:.value.n,p50_ms:.value.p50,p95_ms:.value.p95,failed:.value.failed,invalid:.value.invalid,
        warmup_total:.value.warmup_total,warmup_failed:.value.warmup_failed}))}' \
    >>"$group_records"
done

campaign_manifest="$campaign_root/campaign-evidence.json"
jq -s --arg campaign_id "$TASKGATE_CAMPAIGN_ID" --arg baseline_commit "$TASKGATE_SUBMISSION_COMMIT" \
  --arg source_sha256 "$source_sha" --arg adapter_sha256 "$adapter_sha" \
  --arg binding_path "$dataset_binding" --arg binding_sha256 "$binding_file_sha" \
  --arg binding_section_sha256 "$binding_section_sha" \
  --arg binding_validation_record_sha256 "$binding_validation_record_sha" \
  --argjson fresh_executions "$nonprofile_fresh_executions" \
  --arg closure "$deployment_free_closure" --argjson selected "$selected_segments" \
  '{schema_version:1,record:"taskgate-final-v5-non-profile-smoke-v1",
    status:(if all(.[].cell_results[]; .result == "pass") then "pass" else "fail" end),
    campaign_class:"pilot",pilot_kind:"nonprofile_smoke",publication_eligible:false,formal_campaign:false,
    campaign_id:$campaign_id,baseline_commit:$baseline_commit,source_sha256:$source_sha256,
    adapter_sha256:$adapter_sha256,execution_model:"deployment_free_process",fresh_executions:$fresh_executions,
    deployment_free_closure:$closure,segments_selected:$selected,
    private_dataset_binding:(if $binding_path == "" then {required:false,consumed:false} else
      {required:true,path:$binding_path,sha256:$binding_sha256,
      section_sha256:$binding_section_sha256,current_valid:true,
      validation_record_path:"source/dataset-binding.current-validation.json",
      validation_record_sha256:$binding_validation_record_sha256} end),
    profile_binding:"forbidden",state_inheritance:false,deployments:0,groups:.,cell_results:[.[].cell_results[]]}' \
  "$group_records" >"$campaign_manifest"
chmod 600 "$campaign_manifest"
smoke_status="$(jq -er .status "$campaign_manifest")"
[[ "$smoke_status" == pass || "$nonprofile_failed_executions" -gt 0 ]] || {
  echo "a non-profile group failed although every runner exited cleanly" >&2; exit 1; }
jq -e --argjson planned "$nonprofile_groups" --argjson planned_cells "$nonprofile_cells" \
  --arg closure "$deployment_free_closure" --argjson required "$binding_required" '
  .campaign_class == "pilot" and .publication_eligible == false and
  .formal_campaign == false and .deployments == 0 and (.groups | length) == ($planned | length) and
  ([.groups[].id] | sort) == ([$planned[].id]) and .deployment_free_closure == $closure and
  (if $required then
    .private_dataset_binding.current_valid == true and
    .private_dataset_binding.sha256 == "8eb3344cc93039d221cc45e7501417088682a6035701bc3c4022ab7a6cb41884" and
    .private_dataset_binding.section_sha256 == "ea8aff04db0a1ca78f4f37e15c6565ba57a8720596f86bf91e2aa4924aa182ee"
  else .private_dataset_binding == {required:false,consumed:false} end) and
  all(.groups[]; .private_dataset_binding.consumed == (.id == "scale-outcome-merkle")) and
  (.cell_results | length) == $planned_cells and ([.cell_results[].cell] | unique | length) == $planned_cells and
  (.status == "fail" or all(.cell_results[]; .result == "pass" and .failed == 0 and .invalid == 0)) and
  ([.groups[] | {id, cells: (.cell_results | length)}] | sort_by(.id)) == $planned' \
  "$campaign_manifest" >/dev/null
jq -r '.cell_results | sort_by(.cell)[] |
  "P63E-CELL: cell=\(.cell) result=\(.result) n=\(.n) p50_ms=\(.p50_ms) p95_ms=\(.p95_ms) failed=\(.failed) invalid=\(.invalid) warmups=\(.warmup_total) warmup_failed=\(.warmup_failed)"' \
  "$campaign_manifest"
echo "P63E-STAGE: nonprofile_smoke=$smoke_status failed_executions=$nonprofile_failed_executions closure=$deployment_free_closure cells=$nonprofile_cells/$nonprofile_cells groups=$(jq -r 'map("\(.id)=\(.cells)") | join(",")' <<<"$nonprofile_groups") fresh_executions=$nonprofile_fresh_executions binding_required=$binding_required binding_file_sha256=$binding_file_sha binding_section_sha256=$binding_section_sha deployments=0 campaign_class=pilot publication_eligible=false evidence=$campaign_manifest"
trap - EXIT
[[ "$smoke_status" == pass ]] || exit 1
