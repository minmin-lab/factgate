# shellcheck shell=bash
# The deployment-free execution path, shared by
#   run-profile-campaign.sh          (publication class, inside the marked region),
#   rerun-deployment-free-half.sh    (executes that marked region), and
#   run-nonprofile-smoke.sh          (pilot class, the rehearsal).
# Sourced, never executed. Three rehearsal defects were "the smoke and the
# formal launcher differ" (the unrecorded segment backends, the mutation
# business database, `go run` hiding exit 3); everything that prepares a
# segment, starts its backend, runs its runner and classifies the execution
# now lives here once. What legitimately differs by class is passed in as the
# class argument (pilot / publication): the config's class fields and the
# runner environment's class. The execution proof schema and the group
# finalization stay with each caller (pilot record vs publication split).
#
# Inputs the caller sets: repo, plan, campaign_root, adapter, adapter_sha,
# adapter_manifest, dataset_binding, binding_file_sha, binding_section_sha,
# nonprofile_private_diagnostics, TASKGATE_CAMPAIGN_ID,
# TASKGATE_SUBMISSION_COMMIT. The caller traps EXIT to
# deployment_free_cleanup_backend.

deployment_free_backend_image=postgres@sha256:92620daddcd947f8d5ab5ba66e848702fe443d87fed30c4cea8e389fd78dfc55

# Segment table: id -> "config_source backend_kind binding_kind runner".
# Backend kinds:
#   control          - a fresh PostgreSQL process, Control schema by final-v5-control-init;
#   compiler-fixture - a fresh PostgreSQL process with the compiler fixture;
#   grain-host       - final-v5-grain provisions its own wpmart-grain-* containers and
#                      host processes per arm; the tool and the four production
#                      binaries are built from the frozen checkout per execution;
#   martload-host    - as grain-host for final-v5-martload (wpe5-* environment);
#   mutation-dsn     - a fresh PostgreSQL process whose business database db/init
#                      builds (travel_demo, dataset generators mounted), Control as
#                      postgres and Business as gateway_reader on it.
# Binding kind `binding`: the segment's adapter branch reads the private
# Dataset Binding (only Outcome-Merkle calls loadAdapterDeploymentBinding).
deployment_free_segment_spec() {
  case "$1" in
    scale-outcome-merkle) printf '%s' "evaluation/final-v5-wsl2/config/scale.example.json control binding v5-scale" ;;
    compiler) printf '%s' "evaluation/final-v5-wsl2/config/compiler-scale.example.json compiler-fixture none view-scale" ;;
    naiveledger) printf '%s' "evaluation/final-v5-wsl2/config/naiveledger.publication.json control none v5-naiveledger" ;;
    grain) printf '%s' "evaluation/final-v5-wsl2/config/grain.publication.json grain-host none v5-grain" ;;
    mutation) printf '%s' "evaluation/final-v5-wsl2/config/mutation.publication.json mutation-dsn none v5-mutation" ;;
    martload) printf '%s' "evaluation/final-v5-wsl2/config/martload.publication.json martload-host none v5-martload" ;;
    *) echo "unknown non-profile campaign $1" >&2; return 2 ;;
  esac
}

# No service, ProfileBinding, deployment proof or credential of a profile
# deployment is carried into a deployment-free runner.
deployment_free_unset=(
  -u TASKGATE_FINAL_V5_PROFILE_ALIAS -u TASKGATE_FINAL_V5_CATALOG
  -u TASKGATE_FINAL_V5_CONTROL_DSN -u TASKGATE_FINAL_V5_BUSINESS_DSN
  -u TASKGATE_FINAL_V5_BUSINESS_OBSERVER_DSN -u TASKGATE_FINAL_V5_GATEWAY_URL
  -u TASKGATE_FINAL_V5_OA_URL -u TASKGATE_FINAL_V5_OBJECT_STORE_URL
  -u TASKGATE_FINAL_V5_OBJECT_STORE_ACCESS_KEY -u TASKGATE_FINAL_V5_OBJECT_STORE_SECRET_KEY
  -u TASKGATE_FINAL_V5_CONCURRENCY_TOKEN -u TASKGATE_FINAL_V5_DIRECT_DSN
  -u TASKGATE_FINAL_V5_PROVSQL_DSN -u TASKGATE_FINAL_V5_ATTESTATION_QUALIFICATION
  -u TASKGATE_FINAL_V5_COMPILER_DSN
  -u TASKGATE_DATASET_BINDINGS
  -u TASKGATE_FINAL_V5_BINDING_FILE_SHA256
  -u TASKGATE_FINAL_V5_BINDING_SECTION_SHA256
  -u TASKGATE_FINAL_V5_POSTGRESQL_IDENTITY
)

current_nonprofile_container=""
nonprofile_failed_executions=0
declare -A deployment_free_backend_systems=()

# Removes the current backend with its volumes (np-reh-01 leaked a 28 GB
# anonymous volume per execution) and fails if it is still there.
deployment_free_cleanup_backend() {
  local container="$current_nonprofile_container"
  [[ -n "$container" ]] || return 0
  docker rm --force --volumes "$container" >/dev/null 2>&1 || true
  if docker container inspect "$container" >/dev/null 2>&1; then
    echo "non-profile PostgreSQL process remains after cleanup: $container" >&2
    return 1
  fi
  current_nonprofile_container=""
}

# deployment_free_prepare_segment CLASS SEGMENT
# Writes the segment's selection, class-bound config and adapter identity and
# sets nonprofile_dir, nonprofile_experiment, nonprofile_config_source,
# nonprofile_backend_kind, nonprofile_binding_kind, nonprofile_runner,
# nonprofile_fresh_executions and nonprofile_binding_path.
deployment_free_prepare_segment() {
  local class="$1" segment="$2" spec
  nonprofile_dir="$campaign_root/non-profile/$segment"
  mkdir -m 700 -p "$nonprofile_dir/raw"
  jq -e --arg id "$segment" '.non_profile_campaigns[] | select(.id == $id) | .cells' "$plan" \
    >"$nonprofile_dir/selected-cells.json"
  nonprofile_experiment="$(jq -er --arg id "$segment" '.non_profile_campaigns[] | select(.id == $id) | .experiment_id' "$plan")"
  spec="$(deployment_free_segment_spec "$segment")" || exit 1
  read -r nonprofile_config_source nonprofile_backend_kind nonprofile_binding_kind nonprofile_runner <<<"$spec"
  nonprofile_fresh_executions="$(jq -er --arg id "$segment" \
    '.non_profile_campaigns[] | select(.id == $id) | .fresh_executions' "$plan")"
  nonprofile_binding_path=""
  if [[ "$nonprofile_binding_kind" == binding ]]; then
    [[ -n "$dataset_binding" ]] || { echo "segment $segment reads the private Dataset Binding, none supplied" >&2; exit 2; }
    nonprofile_binding_path="$dataset_binding"
  fi
  case "$class" in
    publication)
      jq --arg campaign "$TASKGATE_CAMPAIGN_ID" --arg commit "$TASKGATE_SUBMISSION_COMMIT" \
        '.campaign_class="publication" | del(.pilot_kind) | .campaign_id=$campaign |
         .submission_commit=$commit | .fresh_root_per_sample=true' "$nonprofile_config_source" \
        >"$nonprofile_dir/config.json" ;;
    pilot)
      jq --arg campaign "$TASKGATE_CAMPAIGN_ID" --arg commit "$TASKGATE_SUBMISSION_COMMIT" \
        '.campaign_class="pilot" | .pilot_kind="nonprofile_smoke" | .campaign_id=$campaign |
         .submission_commit=$commit | .fresh_root_per_sample=true' "$nonprofile_config_source" \
        >"$nonprofile_dir/config.json" ;;
    *) echo "deployment-free class must be pilot or publication" >&2; exit 2 ;;
  esac
  chmod 600 "$nonprofile_dir/config.json" "$nonprofile_dir/selected-cells.json"
  install -m 600 "$adapter_manifest" "$nonprofile_dir/adapter-build.json"
  printf '%s\n' "$adapter_sha" >"$nonprofile_dir/adapter.sha256"
  chmod 600 "$nonprofile_dir/adapter.sha256"
  mkdir -m 700 -p "$nonprofile_private_diagnostics/$segment"
}

# deployment_free_run_execution CLASS SEGMENT REPETITION
# Starts the execution's backend, runs the segment runner (built once and
# executed directly: `go run` turns the runner's exit 3 into 1), removes the
# backend and classifies the execution under rule C (AMENDMENT-v1.14, author
# decision 2026-12-02). Sets nonprofile_backend, nonprofile_backend_image,
# nonprofile_backend_system_identifier, nonprofile_execution_status
# (pass / pass_with_warmup_failures / fail), nonprofile_warmup_total,
# nonprofile_warmup_failed and nonprofile_measured_failed; counts a failed
# execution in nonprofile_failed_executions. A harness error exits 1.
deployment_free_run_execution() {
  local class="$1" segment="$2" repetition="$3"
  local password name_hash database reader_password port dsn runner_bin runner_status raw execution
  local -a backend_args=() execution_env=()
  execution="$(printf 'execution-%02d' "$repetition")"
  raw="$nonprofile_dir/raw/$execution.jsonl"
  nonprofile_backend=none
  nonprofile_backend_system_identifier=""
  nonprofile_backend_image=""
  # Tool-run adapters (grain, martload, mutation) keep each tool record and
  # log here before their scratch directory goes, whatever the sample's fate.
  mkdir -m 700 -p "$nonprofile_dir/tool-retained"
  execution_env=(env "${deployment_free_unset[@]}" GOFLAGS=-buildvcs=false
    TASKGATE_EXPERIMENT_CLASS="$class" TASKGATE_CAMPAIGN_ID="$TASKGATE_CAMPAIGN_ID"
    TASKGATE_FINAL_V5_TOOL_RETAIN_DIR="$nonprofile_dir/tool-retained")
  if [[ -n "$nonprofile_binding_path" ]]; then
    # loadAdapterDeploymentBinding requires the complete pre-start identity
    # tuple: path, actual file digest, and validator-derived section digest.
    execution_env+=(
      "TASKGATE_DATASET_BINDINGS=$nonprofile_binding_path"
      "TASKGATE_FINAL_V5_BINDING_FILE_SHA256=$binding_file_sha"
      "TASKGATE_FINAL_V5_BINDING_SECTION_SHA256=$binding_section_sha"
    )
  fi
  if [[ "$nonprofile_backend_kind" == control || "$nonprofile_backend_kind" == compiler-fixture ||
        "$nonprofile_backend_kind" == mutation-dsn ]]; then
    nonprofile_backend=fresh_postgresql_process
    nonprofile_backend_image="$deployment_free_backend_image"
    password="$(sha256sum /proc/sys/kernel/random/uuid | awk '{print $1}')"
    name_hash="$(printf '%s\0%s\0%s' "$TASKGATE_CAMPAIGN_ID" "$segment" "$repetition" | sha256sum | awk '{print $1}')"
    current_nonprofile_container="taskgate-nonprofile-${name_hash:0:20}-$repetition"
    database=taskgate_nonprofile
    if [[ "$nonprofile_backend_kind" == mutation-dsn ]]; then
      # The mutation suites' PostgreSQL tests (rq3pg) read the reporting views
      # through gateway_reader, so the business database is the one db/init
      # builds (as Compose's business-postgres and the E4 pilot did), not an
      # empty database: with an empty one the unmutated control run itself
      # fails (np-reh-02, 2026-12-02).
      database=travel_demo
      reader_password="$(sha256sum /proc/sys/kernel/random/uuid | awk '{print $1}')"
      backend_args=(--env GATEWAY_DB_PASSWORD="$reader_password"
        --volume "$repo/db/init:/docker-entrypoint-initdb.d:ro"
        --volume "$repo/evaluation/final-v5-wsl2/sql/datasets:/opt/taskgate/final-v5-sql:ro")
    fi
    docker run --detach --name "$current_nonprofile_container" --publish 127.0.0.1::5432 \
      --env POSTGRES_PASSWORD="$password" --env POSTGRES_DB="$database" \
      "${backend_args[@]}" "$nonprofile_backend_image" >/dev/null
    # The image's init temp server listens only on the unix socket and creates
    # POSTGRES_DB late, so pg_isready over the socket reports ready before the
    # database exists. Require a real query on the final TCP listener.
    # db/init takes about 22 s on this host; allow ten times that.
    for attempt in $(seq 1 300); do
      docker exec -e PGPASSWORD="$password" "$current_nonprofile_container" \
        psql -h 127.0.0.1 -U postgres -d "$database" -Atqc 'SELECT 1' >/dev/null 2>&1 && break
      [[ "$attempt" != 300 ]] || { echo "non-profile PostgreSQL process did not become ready" >&2; exit 1; }
      sleep 1
    done
    port="$(docker port "$current_nonprofile_container" 5432/tcp | awk -F: 'END{print $NF}')"
    dsn="postgres://postgres:$password@127.0.0.1:$port/$database?sslmode=disable"
    if [[ "$nonprofile_backend_kind" == mutation-dsn ]]; then
      execution_env+=(
        "CONTROL_TEST_POSTGRES_DSN=postgres://postgres:$password@127.0.0.1:$port/travel_demo?sslmode=disable"
        "BUSINESS_TEST_POSTGRES_DSN=postgres://gateway_reader:$reader_password@127.0.0.1:$port/travel_demo?sslmode=disable"
      )
    elif [[ "$nonprofile_backend_kind" == control ]]; then
      TASKGATE_FINAL_V5_CONTROL_DSN="$dsn" GOFLAGS=-buildvcs=false \
        go run ./evaluation/cmd/final-v5-control-init -dsn-env TASKGATE_FINAL_V5_CONTROL_DSN
      execution_env+=("TASKGATE_FINAL_V5_CONTROL_DSN=$dsn")
    else
      # The three fresh executions are the fixture isolation boundary. Each
      # execution-scoped immutable fixture is shared by its frozen five adapter
      # process replicates, all of which validate it on open.
      docker exec "$current_nonprofile_container" psql -X -v ON_ERROR_STOP=1 \
        -U postgres -d taskgate_nonprofile -c 'CREATE ROLE taskgate_snapshot_owner' >/dev/null
      docker exec -i "$current_nonprofile_container" psql -X -v ON_ERROR_STOP=1 \
        -U postgres -d taskgate_nonprofile <"$repo/db/init/08-final-v5-compiler-fixture.sql" >/dev/null
      execution_env+=("TASKGATE_FINAL_V5_COMPILER_DSN=$dsn")
    fi
    nonprofile_backend_system_identifier="$(docker exec "$current_nonprofile_container" \
      psql -U postgres -d "$database" -Atqc 'SELECT system_identifier FROM pg_control_system()')"
    [[ "$nonprofile_backend_system_identifier" =~ ^[0-9]+$ &&
       -z "${deployment_free_backend_systems[$nonprofile_backend_system_identifier]+present}" ]] || {
      echo "non-profile PostgreSQL system identifier is absent or reused" >&2; exit 1; }
    deployment_free_backend_systems["$nonprofile_backend_system_identifier"]=1
  fi
  if [[ "$nonprofile_backend_kind" == grain-host || "$nonprofile_backend_kind" == martload-host ]]; then
    # final-v5-grain / final-v5-martload provision their own containers and
    # host processes per arm or cell and remove them; the publication class
    # and the grain cap-lift allow-list are checked by every process they start.
    local tool_bin tool tool_name tool_env
    if [[ "$nonprofile_backend_kind" == grain-host ]]; then
      nonprofile_backend=grain_tool_per_arm; tool_name=final-v5-grain; tool_env=TASKGATE_FINAL_V5_GRAIN_BIN
    else
      nonprofile_backend=martload_tool_per_cell; tool_name=final-v5-martload; tool_env=TASKGATE_FINAL_V5_MARTLOAD_BIN
    fi
    tool_bin="$nonprofile_dir/bin-$repetition"
    mkdir -m 700 -p "$tool_bin"
    for tool in "$tool_name:./evaluation/cmd/$tool_name" gateway:./cmd/gateway oa-demo:./cmd/oa-demo \
        snapshot-index:./cmd/snapshot-index snapshot-sidecar-install:./cmd/snapshot-sidecar-install; do
      GOFLAGS=-buildvcs=false go build -buildvcs=false -trimpath -o "$tool_bin/${tool%%:*}" "${tool#*:}"
    done
    execution_env+=("$tool_env=$tool_bin")
  fi
  # The runner is built once and executed directly: `go run` reports any
  # non-zero child status as its own exit 1, which hid the runner's exit 3
  # (recorded failures) from the classification below (np-reh-02).
  runner_bin="$campaign_root/source/runners/$nonprofile_runner"
  if [[ ! -x "$runner_bin" ]]; then
    mkdir -m 700 -p "$campaign_root/source/runners"
    GOFLAGS=-buildvcs=false go build -buildvcs=false -trimpath -o "$runner_bin" "./evaluation/cmd/$nonprofile_runner"
  fi
  runner_status=0
  "${execution_env[@]}" "$runner_bin" -config "$nonprofile_dir/config.json" \
    -deployment-id "$(printf 'deployment-%02d' "$repetition")" -adapter "$adapter" \
    -selected-cells "$nonprofile_dir/selected-cells.json" -deployment-repetition "$repetition" \
    -adapter-stderr-output "$nonprofile_private_diagnostics/$segment/$execution.stderr" \
    -output "$raw" || runner_status=$?
  deployment_free_cleanup_backend || exit 1
  # Exit 3: the closed JSONL holds an outcome for every operation and some
  # measured sample was rejected. Rule C: an execution whose only failures
  # are warmups is pass_with_warmup_failures; a failed or invalid measured
  # sample makes it fail here, where it is known. Nothing is retried; the
  # remaining executions and segments still run. Any other non-zero status is
  # a harness error and stops the launcher.
  case "$runner_status" in
    0|3)
      nonprofile_warmup_total="$(jq -s '[.[] | select(.warmup == true)] | length' "$raw")"
      nonprofile_warmup_failed="$(jq -s '[.[] | select(.warmup == true and .status != "pass")] | length' "$raw")"
      nonprofile_measured_failed="$(jq -s '[.[] | select(.warmup != true and .status != "pass")] | length' "$raw")"
      if [[ "$runner_status" == 3 || "$nonprofile_measured_failed" != 0 ]]; then
        nonprofile_execution_status=fail
        nonprofile_failed_executions=$((nonprofile_failed_executions + 1))
        echo "non-profile execution $segment/$repetition recorded failures; adapter stderr is retained privately at $nonprofile_private_diagnostics/$segment" >&2
      elif [[ "$nonprofile_warmup_failed" != 0 ]]; then
        nonprofile_execution_status=pass_with_warmup_failures
      else
        nonprofile_execution_status=pass
      fi ;;
    *) echo "non-profile runner for $segment/$repetition exited $runner_status" >&2; exit 1 ;;
  esac
  # Every retained line carries the class the runner was given and no
  # ProfileBinding.
  jq -s -e --argjson eligible "$([[ "$class" == publication ]] && echo true || echo false)" \
    'all(.[]; .publication_eligible == $eligible and (.profile_binding | not))' "$raw" >/dev/null || {
    echo "non-profile execution $segment/$repetition retained a sample of the wrong class or with a ProfileBinding" >&2; exit 1; }
}
