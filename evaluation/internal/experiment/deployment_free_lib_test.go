package experiment

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"taskbound.local/agent-data-gateway/evaluation/internal/finalv5profile"
)

func readCampaignScript(t *testing.T, name string) string {
	t.Helper()
	payload, err := os.ReadFile(filepath.Join(campaignScriptsDir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(payload)
}

// One implementation: the smoke, the formal launcher and the re-run all
// source deployment-free-lib.sh, none keeps its own segment table, backend
// start, runner invocation or classification. Three rehearsal defects were
// the two scripts drifting apart (np-reh-02, np-reh-03).
func TestDeploymentFreePathHasOneImplementation(t *testing.T) {
	source := `source "$repo/evaluation/final-v5-wsl2/scripts/deployment-free-lib.sh"`
	smoke, launcher, rerun := readCampaignScript(t, "run-nonprofile-smoke.sh"),
		readCampaignScript(t, "run-profile-campaign.sh"), readCampaignScript(t, "rerun-deployment-free-half.sh")
	for name, text := range map[string]string{"smoke": smoke, "launcher": launcher, "rerun": rerun} {
		if !strings.Contains(text, source) {
			t.Fatalf("%s does not source the shared deployment-free implementation", name)
		}
		for _, forbidden := range []string{
			` mutation-dsn none`, ` grain-host none`, ` martload-host none`, // a private segment table
			`docker run --detach --name "$current_nonprofile_container"`,
			`go run "./evaluation/cmd/$nonprofile_runner"`,
			`final-v5-control-init`,
			`select(.warmup != true and .status != "pass")`,
		} {
			if strings.Contains(text, forbidden) {
				t.Fatalf("%s keeps its own copy of %q", name, forbidden)
			}
		}
	}
	for _, call := range []string{"deployment_free_prepare_segment pilot", "deployment_free_run_execution pilot"} {
		if !strings.Contains(smoke, call) {
			t.Fatalf("smoke lacks %q", call)
		}
	}
	for _, call := range []string{"deployment_free_prepare_segment publication", "deployment_free_run_execution publication"} {
		if !strings.Contains(launcher, call) {
			t.Fatalf("launcher lacks %q", call)
		}
	}
	lib := readCampaignScript(t, "deployment-free-lib.sh")
	for _, required := range []string{
		`postgres@sha256:92620daddcd947f8d5ab5ba66e848702fe443d87fed30c4cea8e389fd78dfc55`,
		`--volume "$repo/db/init:/docker-entrypoint-initdb.d:ro"`,
		`database=travel_demo`,
		`BUSINESS_TEST_POSTGRES_DSN=postgres://gateway_reader:`,
		`psql -U postgres -d "$database" -Atqc 'SELECT system_identifier FROM pg_control_system()'`,
		`GOFLAGS=-buildvcs=false go build -buildvcs=false -trimpath -o "$runner_bin" "./evaluation/cmd/$nonprofile_runner"`,
		`docker rm --force --volumes "$container"`,
		`-u TASKGATE_DATASET_BINDINGS`, `-u TASKGATE_FINAL_V5_COMPILER_DSN`,
		`nonprofile_execution_status=pass_with_warmup_failures`,
		`TASKGATE_EXPERIMENT_CLASS="$class"`,
	} {
		if !strings.Contains(lib, required) {
			t.Fatalf("deployment-free-lib.sh lacks %q", required)
		}
	}
	if strings.Contains(lib, `go run "./evaluation/cmd/$nonprofile_runner"`) {
		t.Fatal("the runner must be built and executed, never `go run`")
	}
}

// The shared segment table resolves exactly the declared segments, and its
// backend kinds map to the backend the split requires each proof to record.
func TestSharedSegmentTableMatchesDeclaredSegmentsAndSplitBackends(t *testing.T) {
	lib := readCampaignScript(t, "deployment-free-lib.sh")
	row := regexp.MustCompile(`(?m)^\s+([a-z-]+)\) printf '%s' "(evaluation/final-v5-wsl2/config/[^ ]+) ([a-z-]+) ([a-z]+) ([a-z0-9-]+)" ;;$`)
	kinds := map[string]string{
		"control": "fresh_postgresql_process", "compiler-fixture": "fresh_postgresql_process",
		"mutation-dsn": "fresh_postgresql_process", "grain-host": "grain_tool_per_arm",
		"martload-host": "martload_tool_per_cell",
	}
	rows := map[string]bool{}
	for _, match := range row.FindAllStringSubmatch(lib, -1) {
		segment, config, kind, binding, runner := match[1], match[2], match[3], match[4], match[5]
		rows[segment] = true
		if nonProfileSegmentBackends[segment] != kinds[kind] {
			t.Fatalf("segment %s: table backend %q, split expects %q", segment, kinds[kind], nonProfileSegmentBackends[segment])
		}
		if (binding == "binding") != (segment == "scale-outcome-merkle") {
			t.Fatalf("segment %s binding kind %q: only Outcome-Merkle reads the private binding", segment, binding)
		}
		if _, err := os.Stat(filepath.Join("..", "..", "..", config)); err != nil {
			t.Fatalf("segment %s config %s: %v", segment, config, err)
		}
		if _, err := os.Stat(filepath.Join("..", "..", "cmd", runner)); err != nil {
			t.Fatalf("segment %s runner %s: %v", segment, runner, err)
		}
	}
	declared := 0
	for _, profile := range []string{"scale", "compiler", "naiveledger", "grain", "mutation", "martload"} {
		for _, segment := range finalv5profile.DeploymentFreeSegmentsOf(profile) {
			if !rows[segment.ID] {
				t.Fatalf("declared segment %s has no row", segment.ID)
			}
			declared++
		}
	}
	if declared != len(rows) || len(rows) != len(nonProfileSegmentBackends) {
		t.Fatalf("declared %d, table %d, split %d", declared, len(rows), len(nonProfileSegmentBackends))
	}
}

// Behaviour of the shared per-execution path, with docker, go and the runner
// stubbed: the backend each segment gets, the database its identity is read
// from (np-reh-03 died reading taskgate_nonprofile from a travel_demo
// container), and the rule-C classification for both classes.
func TestDeploymentFreeExecutionClassifiesAndStartsTheRightBackend(t *testing.T) {
	for _, tool := range []string{"bash", "jq", "sha256sum", "install"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is required", tool)
		}
	}
	repo, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	stubs := t.TempDir()
	writeStub := func(name, body string) {
		if err := os.WriteFile(filepath.Join(stubs, name), []byte("#!/usr/bin/env bash\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// docker: remembers each container's POSTGRES_DB and refuses a psql on
	// another database, as PostgreSQL does.
	writeStub("docker", `state="$STUB_STATE"; cmd="$1"; shift
case "$cmd" in
  run) name=""; db=""; prev=""
       for a in "$@"; do
         [[ "$prev" == --name ]] && name="$a"
         [[ "$a" == POSTGRES_DB=* ]] && db="${a#POSTGRES_DB=}"
         prev="$a"
       done
       echo "$db" >"$state/$name.db"; printf '%s\n' "$@" >"$state/$name.args"; echo id ;;
  exec) while [[ "$1" == -* ]]; do [[ "$1" == -e ]] && shift; shift; done
       name="$1"; shift; db=""; prev=""
       for a in "$@"; do [[ "$prev" == -d ]] && db="$a"; prev="$a"; done
       [[ "$db" == "$(cat "$state/$name.db")" ]] || { echo "FATAL: database \"$db\" does not exist" >&2; exit 2; }
       if [[ "$*" == *system_identifier* ]]; then n=$(ls "$state" | wc -l); echo "7714479557599$n"; fi
       cat >/dev/null 2>&1 || true ;;
  port) echo 127.0.0.1:55432 ;;
  rm) for a in "$@"; do rm -f "$state/$a.db"; done ;;
  container) [[ -e "$state/$3.db" ]] ;;
esac`)
	writeStub("go", `exit 0`)
	for _, testCase := range []struct {
		name, class, segment, mode string
		wantExit                   int
		wantStatus                 string
	}{
		{"clean pass, publication", "publication", "naiveledger", "pass", 0, "pass"},
		{"warmup failure only, publication", "publication", "naiveledger", "warmup-fail", 0, "pass_with_warmup_failures"},
		{"measured failure with exit 0", "publication", "naiveledger", "measured-fail", 0, "fail"},
		{"recorded failures, exit 3", "publication", "naiveledger", "exit3", 0, "fail"},
		{"harness error stops", "publication", "naiveledger", "exit1", 1, ""},
		{"pilot class, warmup failure", "pilot", "naiveledger", "warmup-fail", 0, "pass_with_warmup_failures"},
		{"mutation gets the db/init business database", "publication", "mutation", "pass", 0, "pass"},
		{"mutation, pilot", "pilot", "mutation", "pass", 0, "pass"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			root, state := t.TempDir(), t.TempDir()
			plan := filepath.Join(root, "campaign-plan.json")
			planBody, _ := json.Marshal(map[string]any{"non_profile_campaigns": []map[string]any{
				{"id": testCase.segment, "experiment_id": testCase.segment, "cells": []string{testCase.segment + "/c/paired"}, "fresh_executions": 1}}})
			if err := os.WriteFile(plan, planBody, 0o600); err != nil {
				t.Fatal(err)
			}
			manifest := filepath.Join(root, "adapter.build.json")
			if err := os.WriteFile(manifest, []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
			runner := map[string]string{"naiveledger": "v5-naiveledger", "mutation": "v5-mutation"}[testCase.segment]
			if err := os.MkdirAll(filepath.Join(root, "source", "runners"), 0o700); err != nil {
				t.Fatal(err)
			}
			eligible := map[string]string{"publication": "true", "pilot": "false"}[testCase.class]
			fakeRunner := `out=""; prev=""; for a in "$@"; do [[ "$prev" == -output ]] && out="$a"; prev="$a"; done
w=pass; m=pass; code=0
case "$FAKE_MODE" in warmup-fail) w=fail ;; measured-fail) m=fail ;; exit3) m=invalid; code=3 ;; exit1) exit 1 ;; esac
printf '{"warmup":true,"status":"%s","publication_eligible":` + eligible + `}\n{"warmup":false,"status":"%s","publication_eligible":` + eligible + `}\n' "$w" "$m" >"$out"
env >"$out.env"
exit $code`
			if err := os.WriteFile(filepath.Join(root, "source", "runners", runner), []byte("#!/usr/bin/env bash\n"+fakeRunner), 0o755); err != nil {
				t.Fatal(err)
			}
			script := `set -euo pipefail
repo="$REPO"; plan="$PLAN"; campaign_root="$ROOT"; adapter=/bin/true; adapter_sha=aa; adapter_manifest="$MANIFEST"
dataset_binding=""; binding_file_sha=""; binding_section_sha=""; nonprofile_private_diagnostics="$ROOT/diag"
TASKGATE_CAMPAIGN_ID=c1; TASKGATE_SUBMISSION_COMMIT=0123456789abcdef0123456789abcdef01234567
source "$REPO/evaluation/final-v5-wsl2/scripts/deployment-free-lib.sh"
trap deployment_free_cleanup_backend EXIT
deployment_free_prepare_segment "$CLASS" "$SEGMENT"
deployment_free_run_execution "$CLASS" "$SEGMENT" 1
echo "RESULT status=$nonprofile_execution_status failed=$nonprofile_failed_executions backend=$nonprofile_backend container=[$current_nonprofile_container]"
jq -r .campaign_class "$nonprofile_dir/config.json"`
			command := exec.Command("bash", "-c", script)
			command.Dir = repo
			command.Env = append(os.Environ(), "PATH="+stubs+":"+os.Getenv("PATH"), "STUB_STATE="+state,
				"REPO="+repo, "PLAN="+plan, "ROOT="+root, "MANIFEST="+manifest, "CLASS="+testCase.class,
				"SEGMENT="+testCase.segment, "FAKE_MODE="+testCase.mode)
			output, err := command.CombinedOutput()
			code := 0
			if exitErr, ok := err.(*exec.ExitError); ok {
				code = exitErr.ExitCode()
			} else if err != nil {
				t.Fatal(err)
			}
			if code != testCase.wantExit {
				t.Fatalf("exit %d, want %d: %s", code, testCase.wantExit, output)
			}
			if testCase.wantExit != 0 {
				return
			}
			text := string(output)
			if !strings.Contains(text, "RESULT status="+testCase.wantStatus+" ") ||
				!strings.Contains(text, "backend=fresh_postgresql_process container=[]") ||
				!strings.Contains(text, "\n"+testCase.class+"\n") {
				t.Fatalf("unexpected result: %s", text)
			}
			if testCase.wantStatus == "fail" && !strings.Contains(text, "failed=1 ") {
				t.Fatalf("a failed execution was not counted: %s", text)
			}
			argsFiles, _ := filepath.Glob(filepath.Join(state, "*.args"))
			if len(argsFiles) != 1 {
				t.Fatalf("backend containers started: %d", len(argsFiles))
			}
			args, _ := os.ReadFile(argsFiles[0])
			envDump, _ := os.ReadFile(filepath.Join(root, "non-profile", testCase.segment, "raw", "execution-01.jsonl.env"))
			if !strings.Contains(string(envDump), "TASKGATE_EXPERIMENT_CLASS="+testCase.class+"\n") {
				t.Fatal("the runner did not get the execution's class")
			}
			if testCase.segment == "mutation" {
				if !strings.Contains(string(args), "POSTGRES_DB=travel_demo") || !strings.Contains(string(args), "/db/init:/docker-entrypoint-initdb.d:ro") ||
					!strings.Contains(string(envDump), "BUSINESS_TEST_POSTGRES_DSN=postgres://gateway_reader:") {
					t.Fatalf("mutation backend is not the db/init business database: %s", args)
				}
			} else if !strings.Contains(string(args), "POSTGRES_DB=taskgate_nonprofile") ||
				!strings.Contains(string(envDump), "TASKGATE_FINAL_V5_CONTROL_DSN=") {
				t.Fatalf("control backend is not taskgate_nonprofile: %s", args)
			}
		})
	}
}
