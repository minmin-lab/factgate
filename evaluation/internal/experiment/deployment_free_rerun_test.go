package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// rerunScriptFixture builds a throwaway git repository holding the re-run
// script and a minimal campaign whose deployment-free half failed, so every
// gate that refuses before the split's profile validation can be exercised.
type rerunScriptFixture struct {
	repo, root, binding, commit string
}

func newRerunScriptFixture(t *testing.T) rerunScriptFixture {
	t.Helper()
	for _, tool := range []string{"git", "jq", "sha256sum"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is required", tool)
		}
	}
	repo := t.TempDir()
	run := func(dir string, args ...string) string {
		t.Helper()
		command := exec.Command(args[0], args[1:]...)
		command.Dir = dir
		command.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v %s", args, err, output)
		}
		return strings.TrimSpace(string(output))
	}
	script, err := os.ReadFile(filepath.Join(campaignScriptsDir, "rerun-deployment-free-half.sh"))
	if err != nil {
		t.Fatal(err)
	}
	scripts := filepath.Join(repo, "evaluation", "final-v5-wsl2", "scripts")
	if err := os.MkdirAll(scripts, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scripts, "rerun-deployment-free-half.sh"), script, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".gitignore"), []byte("evaluation/final-v5-wsl2/raw/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run(repo, "git", "init", "-q", "-b", "sealed-test")
	run(repo, "git", "add", "-A")
	run(repo, "git", "commit", "-q", "-m", "fixture")
	run(repo, "git", "remote", "add", "origin", repo)
	run(repo, "git", "fetch", "-q", "origin")
	commit := run(repo, "git", "rev-parse", "HEAD")
	root := filepath.Join(repo, "evaluation", "final-v5-wsl2", "raw", "formal-test-01")
	write := func(rel string, value any) {
		t.Helper()
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		payload, _ := json.Marshal(value)
		if err := os.WriteFile(path, payload, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	binding := filepath.Join(t.TempDir(), "binding.json")
	if err := os.WriteFile(binding, []byte(`{"binding":"fixture"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	bindingSum := sha256.Sum256([]byte(`{"binding":"fixture"}`))
	adapterBytes := []byte("fixture adapter")
	adapterSum := sha256.Sum256(adapterBytes)
	write("campaign-plan.json", map[string]any{"deployments": []any{}})
	write("deployments/a/001/deployment-record.json", map[string]any{"submission_commit": commit})
	write("source/formal-gateway-build.json", map[string]any{"dataset_binding_sha256": hex.EncodeToString(bindingSum[:])})
	write("source/final-v5-adapter.build.json", map[string]any{"binary_sha256": hex.EncodeToString(adapterSum[:]), "submission_commit": commit})
	if err := os.WriteFile(filepath.Join(root, "source", "final-v5-adapter"), adapterBytes, 0o700); err != nil {
		t.Fatal(err)
	}
	write("non-profile/naiveledger/execution-01.json", map[string]any{"status": "fail", "group": "naiveledger"})
	write("non-profile/grain/execution-01.json", map[string]any{"status": "pass", "group": "grain"})
	return rerunScriptFixture{repo: repo, root: root, binding: binding, commit: commit}
}

func (fixture rerunScriptFixture) run(t *testing.T, env []string, args ...string) (int, string) {
	t.Helper()
	command := exec.Command("bash", append([]string{filepath.Join(fixture.repo, "evaluation", "final-v5-wsl2", "scripts",
		"rerun-deployment-free-half.sh")}, args...)...)
	command.Dir = fixture.repo
	command.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"),
		"TASKGATE_DATASET_BINDINGS=" + fixture.binding,
		"DEPLOYMENT_FREE_RERUN_REASON=naiveledger: execution-03 warmup deployment-03-r003-p01-warmup-0004"}, env...)
	output, err := command.CombinedOutput()
	code := 0
	if exitErr, ok := err.(*exec.ExitError); ok {
		code = exitErr.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return code, string(output)
}

// Rule C, re-run of the deployment-free half (AMENDMENT-v1.14, author decision
// 2026-12-02): every gate that can refuse without a real campaign refuses, and
// a refusal never moves or changes the failed half.
func TestDeploymentFreeRerunScriptRefusals(t *testing.T) {
	for _, testCase := range []struct {
		name   string
		setup  func(t *testing.T, fixture rerunScriptFixture) ([]string, []string)
		reason string
	}{
		{"a single segment is never re-run", func(t *testing.T, f rerunScriptFixture) ([]string, []string) {
			return nil, []string{"formal-test-01", "naiveledger"}
		}, "no segment argument"},
		{"a segment selection is refused", func(t *testing.T, f rerunScriptFixture) ([]string, []string) {
			return []string{"TASKGATE_NONPROFILE_SEGMENTS=naiveledger"}, []string{"formal-test-01"}
		}, "segment selection"},
		{"the reason must name a failed segment", func(t *testing.T, f rerunScriptFixture) ([]string, []string) {
			return []string{"DEPLOYMENT_FREE_RERUN_REASON=grain: chosen after seeing results"}, []string{"formal-test-01"}
		}, "must start with a failed segment"},
		{"no failed group, no re-run", func(t *testing.T, f rerunScriptFixture) ([]string, []string) {
			path := filepath.Join(f.root, "non-profile", "naiveledger", "execution-01.json")
			if err := os.WriteFile(path, []byte(`{"status":"pass_with_warmup_failures","group":"naiveledger"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			return nil, []string{"formal-test-01"}
		}, "no group of the deployment-free half is recorded as failed"},
		{"a finalized campaign is never re-run", func(t *testing.T, f rerunScriptFixture) ([]string, []string) {
			if err := os.WriteFile(filepath.Join(f.root, "campaign-evidence.json"), []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
			return nil, []string{"formal-test-01"}
		}, "already finalized"},
		{"a second re-run is refused", func(t *testing.T, f rerunScriptFixture) ([]string, []string) {
			if err := os.WriteFile(filepath.Join(f.root, DeploymentFreeRerunFile), []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
			return nil, []string{"formal-test-01"}
		}, "already re-run once"},
		{"a re-run never mixes trees", func(t *testing.T, f rerunScriptFixture) ([]string, []string) {
			path := filepath.Join(f.root, "deployments", "a", "001", "deployment-record.json")
			if err := os.WriteFile(path, []byte(`{"submission_commit":"`+strings.Repeat("0", 40)+`"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			return nil, []string{"formal-test-01"}
		}, "never mixes trees"},
		{"a re-run never mixes bindings", func(t *testing.T, f rerunScriptFixture) ([]string, []string) {
			if err := os.WriteFile(f.binding, []byte(`{"binding":"another"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			return nil, []string{"formal-test-01"}
		}, "never mixes bindings"},
		{"an unverified profile half is refused", func(t *testing.T, f rerunScriptFixture) ([]string, []string) {
			if _, err := exec.LookPath("go"); err != nil {
				t.Skip("go is required")
			}
			return nil, []string{"formal-test-01"}
		}, "the profile half does not pass"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newRerunScriptFixture(t)
			env, args := testCase.setup(t, fixture)
			code, output := fixture.run(t, env, args...)
			if code == 0 || !strings.Contains(output, testCase.reason) {
				t.Fatalf("exit %d, want refusal %q: %s", code, testCase.reason, output)
			}
			if _, err := os.Stat(filepath.Join(fixture.root, "non-profile", "naiveledger", "execution-01.json")); err != nil {
				t.Fatalf("a refused re-run moved the failed half: %v", err)
			}
			if _, err := os.Stat(filepath.Join(fixture.root, DeploymentFreeAttemptsDir)); !os.IsNotExist(err) {
				t.Fatal("a refused re-run created an attempt")
			}
		})
	}
}

// writeRerunFixture lays out a re-run record and its retained attempt the way
// the script writes them.
func writeRerunFixture(t *testing.T, root, campaign, commit, planSHA string, kept []string) {
	t.Helper()
	attempt := filepath.Join(root, DeploymentFreeAttemptsDir, DeploymentFreeAttemptID)
	if err := os.MkdirAll(filepath.Join(attempt, "non-profile", "naiveledger"), 0o700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"ATTEMPT-NOT-USED-BY-SEAL": "retained\n",
		"non-profile/naiveledger/execution-01.json": `{"status":"fail"}`}
	var manifest strings.Builder
	for _, rel := range []string{"ATTEMPT-NOT-USED-BY-SEAL", "non-profile/naiveledger/execution-01.json"} {
		if err := os.WriteFile(filepath.Join(attempt, rel), []byte(files[rel]), 0o600); err != nil {
			t.Fatal(err)
		}
		manifest.WriteString(sha256Hex([]byte(files[rel])) + "  ./" + rel + "\n")
	}
	manifestPath := filepath.Join(root, DeploymentFreeAttemptsDir, DeploymentFreeAttemptID+".sha256")
	if err := os.WriteFile(manifestPath, []byte(manifest.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	rerun := DeploymentFreeRerun{SchemaVersion: 1, Record: DeploymentFreeRerunRecord, RerunID: campaign + "/deployment-free-rerun-1",
		Of: campaign, Reason: "naiveledger: execution-03 warmup", SubmissionCommit: commit, PlanSHA256: planSHA,
		BindingFileSHA256: strings.Repeat("b", 64), AdapterSHA256: strings.Repeat("a", 64),
		KeptProfileDeployments: len(kept), KeptRecordSHA256: kept,
		FailedAttempt:         DeploymentFreeAttemptsDir + "/" + DeploymentFreeAttemptID,
		FailedAttemptManifest: sha256Hex([]byte(manifest.String())), PreparedAt: "2026-12-04T00:00:00Z"}
	writePublicationFixtureJSON(t, filepath.Join(root, DeploymentFreeRerunFile), rerun)
}

func TestSplitAcceptsOnlyAFaithfulDeploymentFreeRerun(t *testing.T) {
	const campaign, commit = "formal-test-01", "0123456789abcdef0123456789abcdef01234567"
	planSHA := strings.Repeat("c", 64)
	kept := []string{strings.Repeat("1", 64), strings.Repeat("2", 64)}
	load := func(root string, keptNow []string) (*DeploymentFreeRerun, error) {
		return loadDeploymentFreeRerun(root, campaign, commit, planSHA, keptNow, 2)
	}
	if rerun, err := load(t.TempDir(), kept); err != nil || rerun != nil {
		t.Fatalf("a campaign without a re-run: %v %v", rerun, err)
	}
	root := t.TempDir()
	writeRerunFixture(t, root, campaign, commit, planSHA, kept)
	if rerun, err := load(root, kept); err != nil || rerun == nil || rerun.KeptProfileDeployments != 2 {
		t.Fatalf("a faithful re-run was refused: %v", err)
	}
	for _, testCase := range []struct {
		name   string
		change func(root string)
		kept   []string
	}{
		{"kept records differ", func(string) {}, []string{strings.Repeat("1", 64), strings.Repeat("3", 64)}},
		{"retained attempt changed", func(root string) {
			_ = os.WriteFile(filepath.Join(root, DeploymentFreeAttemptsDir, DeploymentFreeAttemptID,
				"non-profile/naiveledger/execution-01.json"), []byte(`{"status":"pass"}`), 0o600)
		}, kept},
		{"retained attempt deleted", func(root string) {
			_ = os.RemoveAll(filepath.Join(root, DeploymentFreeAttemptsDir, DeploymentFreeAttemptID, "non-profile"))
		}, kept},
		{"a second attempt", func(root string) {
			_ = os.MkdirAll(filepath.Join(root, DeploymentFreeAttemptsDir, "attempt-2"), 0o700)
		}, kept},
		{"attempt without record", func(root string) { _ = os.Remove(filepath.Join(root, DeploymentFreeRerunFile)) }, kept},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			root := t.TempDir()
			writeRerunFixture(t, root, campaign, commit, planSHA, kept)
			testCase.change(root)
			if _, err := load(root, testCase.kept); err == nil {
				t.Fatal("refused re-run was accepted")
			}
		})
	}
	other := t.TempDir()
	writeRerunFixture(t, other, "formal-test-02", commit, planSHA, kept)
	if _, err := load(other, kept); err == nil {
		t.Fatal("a re-run record of another campaign was accepted")
	}
}

// The launcher's deployment-free section is delimited exactly once, so the
// re-run executes the launcher's own lines, and the section ends with the split.
func TestLauncherDeploymentFreeSectionIsDelimitedForTheRerun(t *testing.T) {
	payload, err := os.ReadFile(filepath.Join(campaignScriptsDir, "run-profile-campaign.sh"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(payload)
	start, end := "\n  # >>> deployment-free half", "\n  # <<< deployment-free half"
	if strings.Count(text, start) != 1 || strings.Count(text, end) != 1 {
		t.Fatal("deployment-free section markers are not unique")
	}
	section := text[strings.Index(text, start):strings.Index(text, end)]
	for _, required := range []string{`mkdir -m 700 -p "$campaign_root/non-profile"`, "final-v5-split-publication",
		`deployment_free_run_execution publication`, `nonprofile_measured_failed`} {
		if !strings.Contains(section, required) {
			t.Fatalf("deployment-free section lacks %q", required)
		}
	}
	rerun, err := os.ReadFile(filepath.Join(campaignScriptsDir, "rerun-deployment-free-half.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rerun), `eval "$section"`) ||
		!strings.Contains(string(rerun), `source "$repo/evaluation/final-v5-wsl2/scripts/deployment-free-lib.sh"`) ||
		strings.Contains(string(rerun), "go run \"./evaluation/cmd/$nonprofile_runner\"") {
		t.Fatal("the re-run must execute the launcher's section, not a replica")
	}
}
