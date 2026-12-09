package experiment

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

const campaignScriptsDir = "../../final-v5-wsl2/scripts"

// The campaign scripts run on whichever host carries the checkout. A
// hard-coded home or worktree path silently binds them to one machine (the
// v1.13 host's /home/wmm/worktrees/factgate), so every script must derive the
// repository root from its own location or from git.
func TestCampaignScriptsCarryNoHostAbsolutePaths(t *testing.T) {
	scripts, err := filepath.Glob(filepath.Join(campaignScriptsDir, "*.sh"))
	if err != nil || len(scripts) == 0 {
		t.Fatalf("no campaign scripts found: %v", err)
	}
	hostPath := regexp.MustCompile(`/home/[a-z_][a-z0-9_-]*/|/worktrees/factgate`)
	for _, script := range scripts {
		body, err := os.ReadFile(script)
		if err != nil {
			t.Fatal(err)
		}
		if match := hostPath.FindString(string(body)); match != "" {
			t.Errorf("%s hard-codes host path %q", filepath.Base(script), match)
		}
	}
	// The launchers execute these directly (nohup setsid "$repo/.../x.sh"), so a
	// checkout must carry them executable; the v1.13 host ran private copies.
	for _, name := range []string{"launch-formal-campaign.sh", "launch-profile-pilot.sh",
		"nas-mirror-watch.sh", "prune-after-mirror.sh", "seal-and-register-formal.sh", "campaign-monitor.sh",
		"rerun-deployment-free-half.sh"} {
		info, err := os.Stat(filepath.Join(campaignScriptsDir, name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm()&0o111 == 0 {
			t.Errorf("%s is not executable", name)
		}
	}
	launcher, err := os.ReadFile(filepath.Join(campaignScriptsDir, "launch-formal-campaign.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(launcher), `$HOME/logs/prune-after-mirror.sh`) ||
		!strings.Contains(string(launcher), `"$repo/evaluation/final-v5-wsl2/scripts/prune-after-mirror.sh"`) {
		t.Error("formal launcher must start the repository's prune-after-mirror.sh, not a copy under $HOME/logs")
	}
}

// The off-volume evidence mirror is configurable: a host without the v1.13 NAS
// share must name TASKGATE_EVIDENCE_MIRROR, and the named directory must exist
// and accept a write before any deployment starts.
func TestEvidenceMirrorRootRequiresAnExistingWritableDirectory(t *testing.T) {
	helper, err := filepath.Abs(filepath.Join(campaignScriptsDir, "evidence-mirror.sh"))
	if err != nil {
		t.Fatal(err)
	}
	resolve := func(mirror string, unset bool) (string, string, error) {
		script := `source "$1"; taskgate_evidence_mirror_root`
		command := exec.Command("bash", "-c", script, "bash", helper)
		command.Env = []string{"PATH=" + os.Getenv("PATH")}
		if !unset {
			command.Env = append(command.Env, "TASKGATE_EVIDENCE_MIRROR="+mirror)
		}
		var stdout, stderr strings.Builder
		command.Stdout, command.Stderr = &stdout, &stderr
		err := command.Run()
		return strings.TrimSpace(stdout.String()), stderr.String(), err
	}

	writable := t.TempDir()
	if got, stderr, err := resolve(writable, false); err != nil || got != writable {
		t.Fatalf("writable mirror %q resolved to %q (%v): %s", writable, got, err, stderr)
	}
	if leftovers, _ := filepath.Glob(filepath.Join(writable, ".taskgate-mirror-probe.*")); len(leftovers) != 0 {
		t.Fatalf("write probe left %v behind", leftovers)
	}
	missing := filepath.Join(writable, "absent")
	if _, stderr, err := resolve(missing, false); err == nil || !strings.Contains(stderr, "TASKGATE_EVIDENCE_MIRROR="+missing) {
		t.Fatalf("missing mirror directory was accepted or not named: %v %q", err, stderr)
	}
	if _, stderr, err := resolve("relative/mirror", false); err == nil || !strings.Contains(stderr, "TASKGATE_EVIDENCE_MIRROR") {
		t.Fatalf("relative mirror path was accepted: %v %q", err, stderr)
	}
	if os.Geteuid() != 0 {
		readOnly := filepath.Join(writable, "read-only")
		if err := os.Mkdir(readOnly, 0o500); err != nil {
			t.Fatal(err)
		}
		if _, stderr, err := resolve(readOnly, false); err == nil || !strings.Contains(stderr, "not writable") {
			t.Fatalf("read-only mirror was accepted: %v %q", err, stderr)
		}
	}
	if exec.Command("mountpoint", "-q", "/mnt/ctg-pto-dev").Run() != nil {
		if _, stderr, err := resolve("", true); err == nil || !strings.Contains(stderr, "set TASKGATE_EVIDENCE_MIRROR") {
			t.Fatalf("unset mirror without the default share was accepted or not explained: %v %q", err, stderr)
		}
	}
}

// Both launchers resolve the mirror through the shared helper before any
// deployment, and neither hard-requires the v1.13 NAS mount any more.
func TestLaunchersResolveEvidenceMirrorBeforeRunning(t *testing.T) {
	for _, name := range []string{"launch-formal-campaign.sh", "launch-profile-pilot.sh", "nas-mirror-watch.sh"} {
		body, err := os.ReadFile(filepath.Join(campaignScriptsDir, name))
		if err != nil {
			t.Fatal(err)
		}
		text := string(body)
		if strings.Contains(text, "mountpoint -q /mnt/ctg-pto-dev") || strings.Contains(text, `"/mnt/ctg-pto-dev/`) {
			t.Errorf("%s still hard-requires the NAS share", name)
		}
		resolve := strings.Index(text, "taskgate_evidence_mirror_root)")
		if resolve < 0 {
			t.Errorf("%s does not resolve the mirror through evidence-mirror.sh", name)
			continue
		}
		if run := strings.Index(text, "run-profile-campaign.sh ||"); run >= 0 && run < resolve {
			t.Errorf("%s starts the campaign before resolving the mirror", name)
		}
	}
	watcher, err := os.ReadFile(filepath.Join(campaignScriptsDir, "nas-mirror-watch.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(watcher), `sha256sum < "$dst/$r"`) {
		t.Error("mirror watcher no longer re-hashes the mirrored copy")
	}
}

// The per-deployment full snapshot-artifact dump (18 GB with scale-e7) must not
// accumulate across a campaign. The runner removes it itself, but only after
// the profile's own artifacts were materialised from it and the deployment
// record is sealed, and it never removes the materialised profile artifacts.
func TestRunnerRemovesFullArtifactDumpAfterRecordSealed(t *testing.T) {
	body, err := os.ReadFile(filepath.Join(campaignScriptsDir, "run-profile-campaign.sh"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	materialise := strings.Index(text, "go run ./evaluation/cmd/final-v5-profile-artifacts")
	record := strings.Index(text, `files:$files}' >"$record"`)
	removal := strings.Index(text, `rm -rf -- "$full_dump"`)
	if materialise < 0 || record < 0 || removal < 0 {
		t.Fatalf("runner lacks materialisation (%d), record (%d) or dump removal (%d)", materialise, record, removal)
	}
	if removal < record || removal < materialise {
		t.Fatal("runner removes the full dump before the record is sealed or the profile artifacts exist")
	}
	if !strings.Contains(text, `full_dump="$campaign_root/deployments/$alias/$(printf '%03d' "$repetition")/snapshot-index-artifacts-full"`) {
		t.Fatal("runner removes something other than this deployment's full snapshot-artifact dump")
	}
	if strings.Count(text, "rm -rf") != 1 {
		t.Fatalf("runner has %d recursive removals; only the full dump may be removed", strings.Count(text, "rm -rf"))
	}
}

// Only a profile whose registry closure contains final-v5-scale-e7-v1 compiles
// the scale-e7 index; every other deployment runs the seven-publication
// installer. Teardown must name every Compose profile, because the
// profile-gated installer is otherwise left behind by down --remove-orphans.
func TestRunnerCompilesScaleE7OnlyForProfilesThatNeedIt(t *testing.T) {
	body, err := os.ReadFile(filepath.Join(campaignScriptsDir, "run-profile-campaign.sh"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	for _, fragment := range []string{
		`.closure.publications | index("final-v5-scale-e7-v1") != null`,
		`phase1_snapshot_tail=(snapshot-index-scale-e7 snapshot-sidecar-install)`,
		`phase1_snapshot_tail=(snapshot-sidecar-install-no-scale-e7)`,
		`"$profile_registry")"`,
		`deployment compiled scale-e7 without needing it`,
	} {
		if !strings.Contains(text, fragment) {
			t.Errorf("runner lacks %q", fragment)
		}
	}
	if regexp.MustCompile(`(?m)^phase1_(services|jobs)=`).MatchString(text) {
		t.Error("runner still fixes one phase-1 service list for every profile")
	}
	selection := strings.Index(text, `needs_scale_e7="$(jq`)
	bringup := strings.Index(text, `up -d "${phase1_services[@]}"`)
	if selection < 0 || bringup < selection {
		t.Error("runner brings phase 1 up before choosing the snapshot tail")
	}
	downs := regexp.MustCompile(`"\$\{current_compose\[@\]\}"( --profile '\*')? down `).FindAllStringSubmatch(text, -1)
	if len(downs) == 0 {
		t.Fatal("runner never tears the deployment down")
	}
	for _, down := range downs {
		if down[1] == "" {
			t.Errorf("teardown %q omits --profile '*'", down[0])
		}
	}
}

// Execute the runner's own scale-e7 selection program against the committed
// registry, the way the runner does (jq -e under set -e): it must succeed for
// every profile and answer true only for profiles whose closure has scale-e7.
// A bare false from jq -e exits 1 and aborted every non-scale7 deployment.
func TestRunnerScaleE7SelectionRunsForEveryRegistryProfile(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq is not installed")
	}
	body, err := os.ReadFile(filepath.Join(campaignScriptsDir, "run-profile-campaign.sh"))
	if err != nil {
		t.Fatal(err)
	}
	match := regexp.MustCompile(`(?s)needs_scale_e7="\$\(jq (-[a-z]+) --arg alias "\$alias" '(.*?)' "\$profile_registry"\)"`).
		FindStringSubmatch(string(body))
	if match == nil {
		t.Fatal("runner's scale-e7 selection command not found")
	}
	registryPath := filepath.Join("..", "..", "..", "config", "profiles", "registry.json")
	value, err := os.ReadFile(registryPath)
	if err != nil {
		t.Fatal(err)
	}
	var registry struct {
		Profiles []struct {
			Alias   string `json:"alias"`
			Closure struct {
				Publications []string `json:"publications"`
			} `json:"closure"`
		} `json:"profiles"`
	}
	if err := json.Unmarshal(value, &registry); err != nil {
		t.Fatal(err)
	}
	needing := 0
	for _, profile := range registry.Profiles {
		want := "false"
		for _, publication := range profile.Closure.Publications {
			if publication == "final-v5-scale-e7-v1" {
				want = "true"
			}
		}
		if want == "true" {
			needing++
		}
		output, err := exec.Command("jq", match[1], "--arg", "alias", profile.Alias, match[2], registryPath).Output()
		if err != nil {
			t.Errorf("selection for %s failed as the runner would: %v", profile.Alias, err)
			continue
		}
		if got := strings.TrimSpace(string(output)); got != want {
			t.Errorf("selection for %s = %q, want %q", profile.Alias, got, want)
		}
	}
	if needing == 0 {
		t.Fatal("no registry profile needs scale-e7; the selection test proves nothing")
	}
}

// The host-side monitor raises an alarm on stale progress and a vanished
// runner, and clears it when the campaign has ended cleanly.
func TestCampaignMonitorRaisesAndClearsAlarms(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq is required")
	}
	home := t.TempDir()
	repo, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	campaign := "zz-monitor-test-" + strings.ReplaceAll(t.Name(), "/", "-")
	raw := filepath.Join(repo, "evaluation", "final-v5-wsl2", "raw", campaign)
	if err := os.MkdirAll(raw, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(raw) })
	plan := filepath.Join(raw, "campaign-plan.json")
	if err := os.WriteFile(plan, []byte(`{"deployments":[1,2]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(plan, old, old); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(home, "launcher.out")
	// The host clock check is stubbed: a good clock, then a moved tick.
	clockStub := filepath.Join(home, "clock-check")
	writeClock := func(body string) {
		if err := os.WriteFile(clockStub, []byte("#!/usr/bin/env bash\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeClock(`echo '{"tick":10000,"timesyncd":"inactive","mono_raw_ratio":1.0,"wall_backstep_s":0,"status":"pass","problems":[]}'`)
	run := func() (string, bool) {
		command := exec.Command("timeout", "20", "bash", filepath.Join(campaignScriptsDir, "campaign-monitor.sh"), campaign, log, "1")
		command.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "MONITOR_CLOCK_CHECK=" + clockStub}
		_ = command.Run()
		status, _ := os.ReadFile(filepath.Join(home, "logs", campaign+".monitor"))
		_, alarmErr := os.Stat(filepath.Join(home, "logs", campaign+".ALARM"))
		return string(status), alarmErr == nil
	}
	if err := os.MkdirAll(filepath.Join(home, "logs"), 0o700); err != nil {
		t.Fatal(err)
	}
	// A stale deployment with no exit line: the monitor loops, so stop it via
	// an exit line written after the first status appears.
	if err := os.WriteFile(log, []byte("P30-STAGE: deployment_start=a/001 compose_project=p cells=3\nFORMAL_EXIT=1 2026-12-02T00:00:00Z\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	status, alarmed := run()
	if !alarmed || !strings.Contains(status, "ALARM campaign ended: FORMAL_EXIT=1") {
		t.Fatalf("failed campaign did not raise an alarm: %q", status)
	}
	if err := os.WriteFile(log, []byte("P30-STAGE: deployment_start=a/001 compose_project=p cells=3\nFORMAL_EXIT=0 2026-12-02T00:00:00Z\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(plan, time.Now(), time.Now()); err != nil {
		t.Fatal(err)
	}
	status, alarmed = run()
	if alarmed || !strings.Contains(status, "\nok\n") || !strings.Contains(status, "clock=ok") {
		t.Fatalf("a clean finish kept an alarm: %q", status)
	}
	// A clock out of bounds raises its own alarm and is logged (2026-12-03).
	writeClock(`echo '{"tick":10833,"timesyncd":"active","mono_raw_ratio":1.08,"wall_backstep_s":2.5,"status":"fail","problems":["adjtimex tick 10833 != 10000","wall clock stepped back 2.500 s"]}'; exit 1`)
	status, alarmed = run()
	if !alarmed || !strings.Contains(status, "ALARM host clock: adjtimex tick 10833 != 10000; wall clock stepped back 2.500 s") {
		t.Fatalf("a moved clock raised no alarm: %q", status)
	}
	clockLog, err := os.ReadFile(filepath.Join(home, "logs", campaign+".clock.log"))
	if err != nil || !strings.Contains(string(clockLog), `"tick":10833`) {
		t.Fatalf("the clock sample was not logged: %q %v", clockLog, err)
	}
}

// clock-check.py reads the kernel tick without privileges and reports the
// fields the preflight, the monitor and each environment record use.
func TestClockCheckReportsTickTimesyncdAndRatio(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is required")
	}
	script := filepath.Join(campaignScriptsDir, "clock-check.py")
	output, err := exec.Command("python3", script, "--sample", "--window", "0.2").Output()
	if err != nil {
		t.Fatalf("--sample must always succeed: %v", err)
	}
	var report map[string]any
	if err := json.Unmarshal(output, &report); err != nil {
		t.Fatalf("not one JSON record: %q", output)
	}
	for _, field := range []string{"tick", "timesyncd", "mono_raw_ratio", "wall_backstep_s", "status", "problems"} {
		if _, ok := report[field]; !ok {
			t.Fatalf("clock report lacks %s: %s", field, output)
		}
	}
	if err := exec.Command("python3", script, "--preflight", "--window", "5").Run(); err == nil {
		t.Fatal("a preflight window under 60 s was accepted")
	}
	preflight, err := os.ReadFile(filepath.Join(campaignScriptsDir, "preflight-wsl2.sh"))
	if err != nil || !strings.Contains(string(preflight), `clock-check.py" --preflight`) {
		t.Fatal("the publication preflight does not check the host clock")
	}
}
