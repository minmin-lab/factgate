package mutation

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestCatalogueIsFrozenAndInRange checks the catalogue against its patch
// digests, its size, and that every mutant targets production (non-test) code.
func TestCatalogueIsFrozenAndInRange(t *testing.T) {
	catalogue, err := LoadCatalogue(".")
	if err != nil {
		t.Fatal(err)
	}
	if n := len(catalogue.Mutants); n < 30 || n > 50 {
		t.Fatalf("catalogue has %d mutants, want 30..50", n)
	}
	for _, mutant := range catalogue.Mutants {
		if mutant.Category == "" || mutant.Function == "" || mutant.Description == "" {
			t.Errorf("mutant %s metadata incomplete", mutant.ID)
		}
		if !strings.HasPrefix(mutant.File, "internal/") || strings.HasSuffix(mutant.File, "_test.go") {
			t.Errorf("mutant %s targets %s, want production code under internal/", mutant.ID, mutant.File)
		}
	}
}

// TestEveryPatchAppliesToThisTree proves, without touching the tree, that each
// frozen patch still applies to the current production sources (git apply
// --check), so a stale catalogue fails here rather than mid-campaign.
func TestEveryPatchAppliesToThisTree(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Fatal("git is required")
	}
	catalogue, err := LoadCatalogue(".")
	if err != nil {
		t.Fatal(err)
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	for _, mutant := range catalogue.Mutants {
		patch, _ := filepath.Abs(filepath.FromSlash(mutant.Patch))
		cmd := exec.Command("git", "apply", "--check", patch)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("mutant %s does not apply: %v: %s", mutant.ID, err, out)
		}
	}
}

// TestApplyAndRevertRoundTrip applies a real catalogue mutant to a copy of
// its target file and checks that the mutation is present after apply and
// that revert restores the exact pristine bytes.
func TestApplyAndRevertRoundTrip(t *testing.T) {
	catalogue, err := LoadCatalogue(".")
	if err != nil {
		t.Fatal(err)
	}
	var mutant Mutant
	for _, candidate := range catalogue.Mutants {
		if candidate.ID == "m44" {
			mutant = candidate
		}
	}
	if mutant.ID == "" {
		t.Fatal("mutant m44 missing")
	}
	tree := t.TempDir()
	original, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(mutant.File)))
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(tree, filepath.FromSlash(mutant.File))
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, original, 0o644); err != nil {
		t.Fatal(err)
	}
	patch, _ := filepath.Abs(filepath.FromSlash(mutant.Patch))
	ctx := context.Background()
	pristine, err := ApplyMutant(ctx, tree, patch, mutant)
	if err != nil {
		t.Fatal(err)
	}
	mutated, _ := os.ReadFile(target)
	if !strings.Contains(string(mutated), "bitmap.And(right)") || strings.Contains(string(mutated), "bitmap.AndNot(right)") {
		t.Fatal("mutation is not present after apply")
	}
	if err := RevertMutant(ctx, tree, patch, mutant, pristine); err != nil {
		t.Fatal(err)
	}
	restored, _ := os.ReadFile(target)
	if string(restored) != string(original) {
		t.Fatal("revert did not restore the pristine bytes")
	}
	if _, err := ApplyMutant(ctx, tree, patch, Mutant{ID: "wrong", File: "internal/ordinal/missing.go"}); err == nil {
		t.Fatal("applying against a missing target must fail")
	}
}

const fakeCalc = `package fakemod

// Add returns a+b.
func Add(a, b int) int {
	return a + b
}

// Unused is not covered by any test.
func Unused(a int) int {
	return a * 2
}
`

const fakeCalcTest = `package fakemod

import "testing"

func TestAdd(t *testing.T) {
	if Add(2, 2) != 4 || Add(2, 3) != 5 {
		t.Fatal("Add is wrong")
	}
}
`

const fakeOther = `package other

func Two() int { return 2 }
`

const fakeOtherTest = `package other

import "testing"

func TestTwo(t *testing.T) {
	if Two() != 2 {
		t.Fatal("Two is wrong")
	}
}
`

// onePatch builds a unified diff that replaces line (1-based) of content.
func onePatch(file, content string, line int, replacement string) string {
	lines := strings.Split(content, "\n")
	var b strings.Builder
	b.WriteString("diff --git a/" + file + " b/" + file + "\n--- a/" + file + "\n+++ b/" + file + "\n")
	b.WriteString("@@ -" + strconv.Itoa(line-1) + ",3 +" + strconv.Itoa(line-1) + ",3 @@\n")
	b.WriteString(" " + lines[line-2] + "\n-" + lines[line-1] + "\n+" + replacement + "\n " + lines[line] + "\n")
	return b.String()
}

// TestDriverClassifiesKnownMutants runs the real driver on a tiny module: a
// mutant that breaks a tested function must be reported killed with the
// failing test, a mutant in untested code must survive, a mutant that does
// not compile must be stillborn, a suite outside the mutated package's
// dependency closure must be unreachable, and the scratch tree must be
// pristine afterwards.
func TestDriverClassifiesKnownMutants(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Fatal("go is required")
	}
	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module fakemod\n\ngo 1.21\n", "calc.go": fakeCalc, "calc_test.go": fakeCalcTest,
		"other/other.go": fakeOther, "other/other_test.go": fakeOtherTest,
	}
	for name, content := range files {
		if err := os.MkdirAll(filepath.Join(root, filepath.Dir(name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	patches := map[string]string{
		"kill":      onePatch("calc.go", fakeCalc, 5, "\treturn a - b"),
		"survive":   onePatch("calc.go", fakeCalc, 10, "\treturn a * 3"),
		"stillborn": onePatch("calc.go", fakeCalc, 5, "\treturn a +"),
	}
	var mutants []Mutant
	for _, id := range []string{"kill", "survive", "stillborn"} {
		if err := os.WriteFile(filepath.Join(dir, id+".patch"), []byte(patches[id]), 0o644); err != nil {
			t.Fatal(err)
		}
		mutants = append(mutants, Mutant{ID: id, Category: "test", File: "calc.go", Function: "f", Patch: id + ".patch"})
	}
	cfg := Config{
		Root: root, Scratch: filepath.Join(t.TempDir(), "scratch"), ModulePath: "fakemod",
		Env:         []string{"GOWORK=off", "GOFLAGS=", "GOMAXPROCS=2"},
		BuildTarget: []string{"./..."},
		Suites: []Suite{
			{ID: "oracle", Oracle: true, GoTestJSON: true, Timeout: 3 * time.Minute, Packages: []string{"."},
				Command: []string{"go", "test", "-count=1", "-json", "."}},
			{ID: "other", Oracle: true, GoTestJSON: true, Timeout: 3 * time.Minute, Packages: []string{"./other"},
				Command: []string{"go", "test", "-count=1", "-json", "./other"}},
		},
	}
	report, err := Run(context.Background(), cfg, dir, mutants)
	if err != nil {
		t.Fatal(err)
	}
	if report.Control.Status != ControlPassed {
		t.Fatalf("control: %+v", report.Control)
	}
	byID := map[string]MutantResult{}
	for _, result := range report.Mutants {
		byID[result.ID] = result
		if !result.Applied || !result.Reverted {
			t.Errorf("%s: applied=%v reverted=%v", result.ID, result.Applied, result.Reverted)
		}
	}
	if got := byID["kill"]; got.Status != KilledByOracle || got.FirstKiller != "oracle" || got.FirstTest != "fakemod.TestAdd" ||
		SuiteVerdict(got, "other") != Unreachable {
		t.Errorf("kill: %+v", got)
	}
	if got := byID["survive"]; got.Status != Survived || SuiteVerdict(got, "oracle") != Passed {
		t.Errorf("survive: %+v", got)
	}
	if got := byID["stillborn"]; got.Status != Stillborn || got.BuildError == "" {
		t.Errorf("stillborn: %+v", got)
	}
	scratchCalc, _ := os.ReadFile(filepath.Join(cfg.Scratch, "calc.go"))
	if string(scratchCalc) != fakeCalc {
		t.Error("scratch tree is not pristine after the run")
	}
	if markdown := Markdown(report); !strings.Contains(markdown, "| kill | test | f | K | u |") {
		t.Errorf("markdown table row missing:\n%s", markdown)
	}
}

// TestMergeCombinesSuiteVerdicts checks the suite-wise merge: a later report
// adds new suite columns to existing mutants, replaces a rerun suite's
// verdict, keeps the given suite order, and recomputes the status.
func TestMergeCombinesSuiteVerdicts(t *testing.T) {
	suites := []Suite{{ID: "old", Oracle: true}, {ID: "new", Oracle: true}, {ID: "unit"}}
	first := Report{Mutants: []MutantResult{
		{Mutant: Mutant{ID: "a"}, Status: Survived, Suites: []SuiteResult{{Suite: "old", Verdict: Passed}, {Suite: "unit", Verdict: Passed}}},
		{Mutant: Mutant{ID: "b"}, Status: KilledUnitOnly, Suites: []SuiteResult{{Suite: "old", Verdict: Passed}, {Suite: "unit", Verdict: Killed}}},
		{Mutant: Mutant{ID: "c"}, Status: Stillborn},
	}}
	second := Report{Mutants: []MutantResult{
		{Mutant: Mutant{ID: "a"}, Suites: []SuiteResult{{Suite: "new", Verdict: Killed, FailedTests: []string{"p.TestNew"}}}},
		{Mutant: Mutant{ID: "b"}, Suites: []SuiteResult{{Suite: "new", Verdict: Passed}}},
	}}
	merged := Merge(suites, first, second)
	byID := map[string]MutantResult{}
	for _, result := range merged.Mutants {
		byID[result.ID] = result
	}
	if got := byID["a"]; got.Status != KilledByOracle || got.FirstKiller != "new" || len(got.Suites) != 3 ||
		got.Suites[0].Suite != "old" || got.Suites[1].Suite != "new" {
		t.Errorf("a: %+v", got)
	}
	if got := byID["b"]; got.Status != KilledUnitOnly || SuiteVerdict(got, "new") != Passed {
		t.Errorf("b: %+v", got)
	}
	if got := byID["c"]; got.Status != Stillborn {
		t.Errorf("c: %+v", got)
	}
}
