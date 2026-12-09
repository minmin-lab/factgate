package experiment

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The --register step must write this campaign's launch time, seal time and
// host into the publication pointer. It used to update only the fields
// campaign-evidence.json carries, so the v1.13 launched_at/sealed_at/host
// (including the old formal Gateway image) survived into the new pointer, and
// it re-indented the whole file. The script now requires LAUNCHED_AT and
// CAMPAIGN_HOST; this test runs its pointer-switch program on a copy of the
// tracked pointer.
func TestSealRegisterWritesThisCampaignsLaunchSealAndHost(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is required")
	}
	script, err := os.ReadFile(filepath.Join(campaignScriptsDir, "seal-and-register-formal.sh"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(script)
	if !strings.Contains(text, `"${LAUNCHED_AT:-}"`) || !strings.Contains(text, `-n "${CAMPAIGN_HOST:-}"`) {
		t.Fatal("--register does not require LAUNCHED_AT and CAMPAIGN_HOST")
	}
	start := strings.Index(text, "<<'PY'\n")
	end := strings.Index(text, "\nPY\n")
	if start < 0 || end < start {
		t.Fatal("pointer-switch program not found")
	}
	program := text[start+len("<<'PY'\n") : end]
	dir := t.TempDir()
	pointer := filepath.Join(dir, "evaluation", "final-v5-wsl2", "publication-evidence-v1.json")
	original, err := os.ReadFile(filepath.Join("..", "..", "final-v5-wsl2", "publication-evidence-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	evidence := filepath.Join(dir, "evaluation", "final-v5-wsl2", "raw", "c1", "campaign-evidence.json")
	if err := os.MkdirAll(filepath.Dir(evidence), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pointer, original, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(evidence, []byte(`{"profile_cells":181,"total_cells":253}`), 0o600); err != nil {
		t.Fatal(err)
	}
	command := exec.Command("python3", "-", "c1", strings.Repeat("d", 64), strings.Repeat("c", 40), "63",
		"final-v5-contracts-v1.14", "2026-12-03T01:00:00Z", "2026-12-05T02:00:00Z", "new host")
	command.Dir = dir
	command.Stdin = strings.NewReader(program)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("pointer switch failed: %v %s", err, output)
	}
	updated, err := os.ReadFile(pointer)
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		Campaign map[string]any `json:"campaign"`
	}
	if err := json.Unmarshal(updated, &document); err != nil {
		t.Fatal(err)
	}
	c := document.Campaign
	if c["launched_at"] != "2026-12-03T01:00:00Z" || c["sealed_at"] != "2026-12-05T02:00:00Z" || c["host"] != "new host" ||
		c["id"] != "c1" || c["deployments"] != float64(63) || c["total_cells"] != float64(253) ||
		c["contract_release"] != "final-v5-contracts-v1.14" {
		t.Fatalf("pointer kept stale or wrong values: %v", c)
	}
	// Only switched lines change: the file keeps its indentation.
	oldLines, newLines := strings.Split(string(original), "\n"), strings.Split(string(updated), "\n")
	if len(oldLines) != len(newLines) || oldLines[1] != newLines[1] {
		t.Fatal("pointer file was re-indented or restructured")
	}
}
