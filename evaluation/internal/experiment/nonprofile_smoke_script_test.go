package experiment

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNonProfileSmokeLauncherIsPilotOnlyAndReusesFrozenRunners(t *testing.T) {
	path := filepath.Join("..", "..", "final-v5-wsl2", "scripts", "run-nonprofile-smoke.sh")
	payload, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	script := string(payload)
	for _, required := range []string{
		`-campaign-class publication -require-ready`,
		`source "$repo/evaluation/final-v5-wsl2/scripts/deployment-free-lib.sh"`,
		`deployment_free_prepare_segment pilot "$nonprofile_id"`,
		`for repetition in $(seq 1 "$group_fresh_executions"); do`,
		`deployment_free_run_execution pilot "$nonprofile_id" "$repetition"`,
		`[[ ! -e "$nonprofile_private_diagnostics" ]] || { echo "refusing to reuse`,
		`deployment_free_cleanup_backend || status=1`,
		`final-v5-split-publication`,
		`final-v5 nonprofile-finalize`,
		`group_summary_sha256`,
		`raw_execution_sha256`,
		`db/init/08-final-v5-compiler-fixture.sql`,
		`if [[ "$binding_required" == true ]]; then`,
		`deployment_free_closure:$closure,segments_selected:$selected`,
		`all(.groups[]; .private_dataset_binding.consumed == (.id == "scale-outcome-merkle"))`,
		`expected_binding_sha=8eb3344cc93039d221cc45e7501417088682a6035701bc3c4022ab7a6cb41884`,
		`expected_binding_section_sha=ea8aff04db0a1ca78f4f37e15c6565ba57a8720596f86bf91e2aa4924aa182ee`,
		`$adapter" --validate-binding`,
		`current_valid:true`,
		`private_path:$path`,
		`binding_section_sha="$(jq -er .final_v5_adapter_sha256 "$binding_validator_raw")"`,
		`final_v5_adapter_sha256:$section_sha256`,
		`binding_consumed=`,
		`[[ "$smoke_status" == pass ]] || exit 1`,
		`campaign_class:"pilot",pilot_kind:"nonprofile_smoke",publication_eligible:false,formal_campaign:false`,
		`profile_binding:"forbidden"`,
		`P63E-CELL: cell=`,
		`cells=$nonprofile_cells/$nonprofile_cells`,
		`deployments=0`,
	} {
		if !strings.Contains(script, required) {
			t.Fatalf("non-profile smoke launcher lacks %q", required)
		}
	}
	for _, forbidden := range []string{
		"docker compose",
		"run-deployment.sh",
		"run-profile-campaign.sh",
		"-profile-binding",
		"final-v5 evidence",
		"/evidence/manifest.json",
	} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("non-profile smoke launcher contains deployment/profile path %q", forbidden)
		}
	}
}

func TestNonProfileBindingInjectionMatchesStaticAdapterConsumers(t *testing.T) {
	adapterPath := filepath.Join("..", "..", "cmd", "final-v5-adapter")
	bindingPayload, err := os.ReadFile(filepath.Join(adapterPath, "adapter_bindings.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{
		`os.Getenv("TASKGATE_DATASET_BINDINGS")`,
		`os.Getenv("TASKGATE_FINAL_V5_BINDING_FILE_SHA256")`,
		`os.Getenv("TASKGATE_FINAL_V5_BINDING_SECTION_SHA256")`,
	} {
		if !strings.Contains(string(bindingPayload), required) {
			t.Fatalf("binding loader no longer requires audited environment %q", required)
		}
	}
	scalePayload, err := os.ReadFile(filepath.Join(adapterPath, "scale.go"))
	if err != nil {
		t.Fatal(err)
	}
	scale := string(scalePayload)
	// The Outcome-Merkle branch acquires the binding through
	// outcomeMerkleBinding, which is loadAdapterDeploymentBinding in every
	// non-test file (the segment contract test may substitute a fixture).
	if !strings.Contains(string(bindingPayload), "var outcomeMerkleBinding = loadAdapterDeploymentBinding\n") {
		t.Fatal("outcomeMerkleBinding is no longer the audited binding loader")
	}
	sources, err := filepath.Glob(filepath.Join(adapterPath, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, source := range sources {
		if strings.HasSuffix(source, "_test.go") {
			continue
		}
		payload, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Count(string(payload), "outcomeMerkleBinding =") > 0 &&
			!strings.Contains(string(payload), "var outcomeMerkleBinding = loadAdapterDeploymentBinding\n") ||
			strings.Count(string(payload), "outcomeMerkleBinding =") > 1 {
			t.Fatalf("%s reassigns outcomeMerkleBinding outside a test", source)
		}
	}
	consumers := map[string]string{`case "outcome-merkle":`: "outcomeMerkleBinding()",
		`case "taskgate_scale_extreme":`: "loadAdapterDeploymentBinding()"}
	for _, workload := range []string{`case "outcome-merkle":`, `case "taskgate_scale_extreme":`} {
		start := strings.Index(scale, workload)
		if start < 0 {
			t.Fatalf("Scale adapter lacks %s", workload)
		}
		rest := scale[start:]
		end := strings.Index(rest[len(workload):], "\n\tcase ")
		if end >= 0 {
			rest = rest[:len(workload)+end]
		}
		if !strings.Contains(rest, consumers[workload]) {
			t.Fatalf("%s no longer consumes the private binding", workload)
		}
	}
	compilerPayload, err := os.ReadFile(filepath.Join(adapterPath, "compiler.go"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(compilerPayload), "loadAdapterDeploymentBinding()") {
		t.Fatal("Compiler unexpectedly consumes the private Dataset Binding")
	}
}
