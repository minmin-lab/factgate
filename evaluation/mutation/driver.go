// Package mutation measures how many seeded accounting bugs the correctness
// evidence of the paper detects. Each mutant is a frozen patch against
// production code. The driver applies one mutant at a time to a scratch copy
// of the tree, checks that it compiles, runs every detection suite in a fixed
// order with a timeout, records which suites fail (and the failing tests), and
// reverts the patch, checking that the file is byte-identical to the pristine
// copy again. The repository tree itself is never modified.
package mutation

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Mutant is one catalogue entry (see gen_patches.py).
type Mutant struct {
	ID          string `json:"id"`
	Category    string `json:"category"`
	File        string `json:"file"`
	Function    string `json:"function"`
	Description string `json:"description"`
	Patch       string `json:"patch"`
	PatchSHA256 string `json:"patch_sha256"`
}

// Catalogue is evaluation/mutation/mutants.json.
type Catalogue struct {
	Schema  string   `json:"schema"`
	Mutants []Mutant `json:"mutants"`
}

// Suite is one detector. Packages are the import paths whose test binaries
// (or, for a command, whose binary) the suite builds; they decide
// reachability: a suite whose dependency closure does not contain the mutated
// package cannot observe the mutant and is reported as unreachable without
// being run.
type Suite struct {
	ID       string        `json:"id"`
	Label    string        `json:"label"`
	Oracle   bool          `json:"oracle"`
	Packages []string      `json:"packages"`
	Command  []string      `json:"command"`
	NeedsDSN bool          `json:"needs_dsn"`
	Timeout  time.Duration `json:"timeout_ns"`
	// UnitOfMutant replaces the package list with the mutated package.
	UnitOfMutant bool `json:"unit_of_mutant"`
	// Tests is the go test -json flavour; otherwise only the exit status counts.
	GoTestJSON bool `json:"go_test_json"`
}

// Verdict values of one suite on one mutant.
const (
	Killed      = "killed"
	Passed      = "passed"
	Unreachable = "unreachable"
	NotRun      = "not_run"
	TimedOut    = "timeout"
)

// SuiteResult is the verdict of one suite on one mutant.
type SuiteResult struct {
	Suite       string   `json:"suite"`
	Verdict     string   `json:"verdict"`
	FailedTests []string `json:"failed_tests,omitempty"`
	// SkippedTests lists top-level tests that skipped (for example for want of
	// a DSN); a skipped test is never evidence of detection or of a pass.
	SkippedTests []string `json:"skipped_tests,omitempty"`
	Detail       string   `json:"detail,omitempty"`
	Seconds      float64  `json:"seconds"`
}

// Mutant status values.
const (
	Stillborn      = "stillborn"
	KilledByOracle = "killed_by_oracle"
	KilledUnitOnly = "killed_by_unit_tests_only"
	Survived       = "survived"
	ControlPassed  = "control_passed"
	ControlFailed  = "control_failed"
)

// MutantResult is the outcome of one mutant.
type MutantResult struct {
	Mutant
	Status       string        `json:"status"`
	FirstKiller  string        `json:"first_killer,omitempty"`
	FirstTest    string        `json:"first_failed_test,omitempty"`
	BuildError   string        `json:"build_error,omitempty"`
	Suites       []SuiteResult `json:"suites"`
	Applied      bool          `json:"applied_verified"`
	Reverted     bool          `json:"reverted_verified"`
	TotalSeconds float64       `json:"seconds"`
}

// Config drives one run.
type Config struct {
	Root        string // repository root (read only)
	Scratch     string // scratch tree; created by Prepare
	ModulePath  string
	Suites      []Suite
	Probes      map[string]string // scratch-relative destination -> source path (relative to Root)
	Env         []string          // extra environment for every child
	HasDSN      bool
	LogDir      string
	BuildTarget []string // packages compiled to decide stillbirth
	Log         func(format string, args ...any)
}

func (c Config) logf(format string, args ...any) {
	if c.Log != nil {
		c.Log(format, args...)
	}
}

// LoadCatalogue reads and verifies the frozen catalogue: every patch exists
// and has the recorded SHA-256.
func LoadCatalogue(dir string) (Catalogue, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "mutants.json"))
	if err != nil {
		return Catalogue{}, err
	}
	var catalogue Catalogue
	if err := json.Unmarshal(raw, &catalogue); err != nil {
		return Catalogue{}, err
	}
	seen := map[string]bool{}
	for _, mutant := range catalogue.Mutants {
		if mutant.ID == "" || seen[mutant.ID] {
			return Catalogue{}, fmt.Errorf("mutant id %q is empty or duplicated", mutant.ID)
		}
		seen[mutant.ID] = true
		patch, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(mutant.Patch)))
		if err != nil {
			return Catalogue{}, err
		}
		if sum := sha256Hex(patch); sum != mutant.PatchSHA256 {
			return Catalogue{}, fmt.Errorf("mutant %s patch SHA-256 %s, catalogue says %s", mutant.ID, sum, mutant.PatchSHA256)
		}
	}
	return catalogue, nil
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func fileSHA256(name string) (string, error) {
	data, err := os.ReadFile(name)
	if err != nil {
		return "", err
	}
	return sha256Hex(data), nil
}

// Prepare copies the repository working tree (without .git) into Scratch and
// installs the probe files.
func Prepare(ctx context.Context, cfg Config) error {
	if cfg.Scratch == "" || cfg.Scratch == cfg.Root {
		return errors.New("scratch tree must differ from the repository root")
	}
	if err := os.RemoveAll(cfg.Scratch); err != nil {
		return err
	}
	if err := os.MkdirAll(cfg.Scratch, 0o755); err != nil {
		return err
	}
	script := `tar --exclude=./.git --exclude=./evaluation/mutation/results -C "$1" -cf - . | tar -C "$2" -xf -`
	if out, err := exec.CommandContext(ctx, "sh", "-c", script, "sh", cfg.Root, cfg.Scratch).CombinedOutput(); err != nil {
		return fmt.Errorf("copy tree: %v: %s", err, out)
	}
	for destination, source := range cfg.Probes {
		data, err := os.ReadFile(filepath.Join(cfg.Root, source))
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(cfg.Scratch, destination), data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// ApplyMutant applies the patch inside tree and verifies that the target file
// changed and that the patch is now reversible. It returns the pristine hash.
func ApplyMutant(ctx context.Context, tree, patchPath string, mutant Mutant) (string, error) {
	target := filepath.Join(tree, filepath.FromSlash(mutant.File))
	before, err := fileSHA256(target)
	if err != nil {
		return "", err
	}
	if out, err := gitApply(ctx, tree, patchPath, false); err != nil {
		return "", fmt.Errorf("apply %s: %v: %s", mutant.ID, err, out)
	}
	after, err := fileSHA256(target)
	if err != nil {
		return "", err
	}
	if after == before {
		return "", fmt.Errorf("apply %s: %s unchanged", mutant.ID, mutant.File)
	}
	if out, err := gitCommand(ctx, tree, "apply", "--check", "-R", patchPath); err != nil {
		return "", fmt.Errorf("apply %s: patch not reversible: %v: %s", mutant.ID, err, out)
	}
	return before, nil
}

// RevertMutant reverses the patch and verifies the file hash equals pristine.
func RevertMutant(ctx context.Context, tree, patchPath string, mutant Mutant, pristine string) error {
	if out, err := gitApply(ctx, tree, patchPath, true); err != nil {
		return fmt.Errorf("revert %s: %v: %s", mutant.ID, err, out)
	}
	after, err := fileSHA256(filepath.Join(tree, filepath.FromSlash(mutant.File)))
	if err != nil {
		return err
	}
	if after != pristine {
		return fmt.Errorf("revert %s: %s differs from pristine", mutant.ID, mutant.File)
	}
	return nil
}

func gitApply(ctx context.Context, tree, patchPath string, reverse bool) ([]byte, error) {
	args := []string{"apply"}
	if reverse {
		args = append(args, "-R")
	}
	return gitCommand(ctx, tree, append(args, patchPath)...)
}

func gitCommand(ctx context.Context, tree string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = tree
	// Outside a repository git apply acts as a plain patch tool; make sure the
	// scratch tree is never mistaken for a part of an enclosing repository.
	cmd.Env = append(os.Environ(), "GIT_CEILING_DIRECTORIES="+filepath.Dir(tree))
	return cmd.CombinedOutput()
}

// Deps returns the dependency closure of the suite packages (tests included).
func Deps(ctx context.Context, cfg Config, packages []string) (map[string]bool, error) {
	args := append([]string{"list", "-test", "-deps"}, packages...)
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = cfg.Scratch
	cmd.Env = append(os.Environ(), cfg.Env...)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list %v: %w", packages, err)
	}
	result := map[string]bool{}
	for _, line := range strings.Fields(string(out)) {
		result[line] = true
	}
	return result, nil
}

func mutantPackage(cfg Config, mutant Mutant) string {
	if dir := path.Dir(mutant.File); dir != "." {
		return cfg.ModulePath + "/" + dir
	}
	return cfg.ModulePath
}

// Merge combines reports suite by suite: for each mutant, a suite verdict in
// a later report replaces the same suite's verdict in an earlier one (used
// when a corrected mutant is rerun alone, or when new detector suites are run
// over an existing campaign). The result lists suites in the given order and
// recomputes each mutant's status from the merged verdicts.
func Merge(suites []Suite, reports ...Report) Report {
	merged := reports[0]
	merged.Suites = suites
	verdicts := map[string]map[string]SuiteResult{}
	results := map[string]MutantResult{}
	var order []string
	for _, report := range reports {
		for _, result := range report.Mutants {
			if _, present := results[result.ID]; !present {
				order = append(order, result.ID)
				verdicts[result.ID] = map[string]SuiteResult{}
			}
			previous := results[result.ID]
			if result.Status == Stillborn || (previous.Status == Stillborn && len(result.Suites) == 0) {
				results[result.ID] = result
				verdicts[result.ID] = map[string]SuiteResult{}
				continue
			}
			for _, suite := range result.Suites {
				verdicts[result.ID][suite.Suite] = suite
			}
			result.TotalSeconds += previous.TotalSeconds
			results[result.ID] = result
		}
		if report.Finished != "" {
			merged.Finished = report.Finished
		}
		merged.HasDSN = merged.HasDSN && report.HasDSN
	}
	sort.Strings(order)
	merged.Mutants = nil
	for _, id := range order {
		result := results[id]
		if result.Status != Stillborn {
			result.Suites = nil
			result.FirstKiller, result.FirstTest = "", ""
			for _, suite := range suites {
				if verdict, present := verdicts[id][suite.ID]; present {
					result.Suites = append(result.Suites, verdict)
				}
			}
			result.Status = classify(suites, &result, false)
		}
		merged.Mutants = append(merged.Mutants, result)
	}
	return merged
}

// Run executes the control run (no mutant) and every mutant.
func Run(ctx context.Context, cfg Config, dir string, mutants []Mutant) (Report, error) {
	report := Report{Schema: "factgate-mutation-results-v1", Started: time.Now().UTC().Format(time.RFC3339),
		Suites: cfg.Suites, HasDSN: cfg.HasDSN}
	if err := Prepare(ctx, cfg); err != nil {
		return report, err
	}
	deps := map[string]map[string]bool{}
	for _, suite := range cfg.Suites {
		if suite.UnitOfMutant {
			continue
		}
		closure, err := Deps(ctx, cfg, suite.Packages)
		if err != nil {
			return report, err
		}
		deps[suite.ID] = closure
	}
	control := runSuites(ctx, cfg, Mutant{ID: "control", File: ""}, deps)
	report.Control = control
	if control.Status != ControlPassed {
		return report, fmt.Errorf("control run failed: %+v", control.Suites)
	}
	for _, mutant := range mutants {
		started := time.Now()
		patchPath, err := filepath.Abs(filepath.Join(dir, filepath.FromSlash(mutant.Patch)))
		if err != nil {
			return report, err
		}
		pristine, err := ApplyMutant(ctx, cfg.Scratch, patchPath, mutant)
		if err != nil {
			return report, err
		}
		result := runSuites(ctx, cfg, mutant, deps)
		result.Applied = true
		if err := RevertMutant(ctx, cfg.Scratch, patchPath, mutant, pristine); err != nil {
			return report, err
		}
		result.Reverted = true
		result.TotalSeconds = time.Since(started).Seconds()
		cfg.logf("%s %-26s first=%s (%s) %.0fs", mutant.ID, result.Status, result.FirstKiller, result.FirstTest, result.TotalSeconds)
		report.Mutants = append(report.Mutants, result)
	}
	report.Finished = time.Now().UTC().Format(time.RFC3339)
	return report, nil
}

func runSuites(ctx context.Context, cfg Config, mutant Mutant, deps map[string]map[string]bool) MutantResult {
	result := MutantResult{Mutant: mutant}
	isControl := mutant.File == ""
	if !isControl {
		if out, err := runCommand(ctx, cfg, append([]string{"go", "build"}, cfg.BuildTarget...), 10*time.Minute); err != nil {
			result.Status = Stillborn
			result.BuildError = tail(out, 1200)
			return result
		}
		// The mutated package's test binary must also build and pass the vet
		// checks that go test applies; otherwise every go test suite would
		// "detect" the mutant through a build failure, not through behaviour.
		if out, err := runCommand(ctx, cfg, []string{"go", "test", "-count=1", "-run", "^$", "./" + path.Dir(mutant.File)},
			10*time.Minute); err != nil {
			result.Status = Stillborn
			result.BuildError = tail(out, 1200)
			return result
		}
	}
	pkg := ""
	if !isControl {
		pkg = mutantPackage(cfg, mutant)
	}
	for _, suite := range cfg.Suites {
		command := append([]string(nil), suite.Command...)
		if suite.UnitOfMutant {
			if isControl {
				continue
			}
			command = append(command, "./"+path.Dir(mutant.File))
		} else if !isControl && !deps[suite.ID][pkg] {
			result.Suites = append(result.Suites, SuiteResult{Suite: suite.ID, Verdict: Unreachable,
				Detail: pkg + " is not in the dependency closure of " + strings.Join(suite.Packages, " ")})
			continue
		}
		if suite.NeedsDSN && !cfg.HasDSN {
			result.Suites = append(result.Suites, SuiteResult{Suite: suite.ID, Verdict: NotRun, Detail: "no PostgreSQL DSN"})
			continue
		}
		result.Suites = append(result.Suites, runSuite(ctx, cfg, suite, command, mutant.ID))
	}
	result.Status = classify(cfg.Suites, &result, isControl)
	return result
}

func classify(suites []Suite, result *MutantResult, isControl bool) string {
	oracle := map[string]bool{}
	for _, suite := range suites {
		oracle[suite.ID] = suite.Oracle
	}
	if isControl {
		for _, suite := range result.Suites {
			if suite.Verdict != Passed && suite.Verdict != NotRun {
				return ControlFailed
			}
		}
		return ControlPassed
	}
	unitKilled := false
	for _, suite := range result.Suites {
		if suite.Verdict != Killed && suite.Verdict != TimedOut {
			continue
		}
		if result.FirstKiller == "" {
			result.FirstKiller = suite.Suite
			if len(suite.FailedTests) > 0 {
				result.FirstTest = suite.FailedTests[0]
			}
		}
		if oracle[suite.Suite] {
			return KilledByOracle
		}
		unitKilled = true
	}
	if unitKilled {
		return KilledUnitOnly
	}
	return Survived
}

func runSuite(ctx context.Context, cfg Config, suite Suite, command []string, label string) SuiteResult {
	started := time.Now()
	out, err := runCommand(ctx, cfg, command, suite.Timeout)
	result := SuiteResult{Suite: suite.ID, Seconds: time.Since(started).Seconds()}
	if cfg.LogDir != "" {
		_ = os.MkdirAll(cfg.LogDir, 0o755)
		_ = os.WriteFile(filepath.Join(cfg.LogDir, label+"-"+suite.ID+".log"), out, 0o644)
	}
	var failed []string
	if suite.GoTestJSON {
		failed = failedTests(out)
		result.SkippedTests = testsWithAction(out, "skip")
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		result.Verdict = TimedOut
		result.Detail = "timeout after " + suite.Timeout.String()
	case err != nil:
		result.Verdict = Killed
		result.FailedTests = failed
		if len(failed) == 0 {
			result.Detail = tail(out, 600)
		} else {
			result.Detail = firstFailureOutput(out, failed[0])
		}
	default:
		result.Verdict = Passed
	}
	return result
}

func runCommand(ctx context.Context, cfg Config, command []string, timeout time.Duration) ([]byte, error) {
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, command[0], command[1:]...)
	cmd.Dir = cfg.Scratch
	cmd.Env = append(os.Environ(), cfg.Env...)
	cmd.WaitDelay = 10 * time.Second
	var buffer bytes.Buffer
	cmd.Stdout = &buffer
	cmd.Stderr = &buffer
	err := cmd.Run()
	if runCtx.Err() == context.DeadlineExceeded {
		return buffer.Bytes(), context.DeadlineExceeded
	}
	return buffer.Bytes(), err
}

type testEvent struct {
	Action  string
	Package string
	Test    string
	Output  string
}

// failedTests extracts failing tests (package-qualified) from go test -json
// output. A package that fails without a failing test (build failure, panic in
// init, TestMain) is reported as "<package>".
func failedTests(out []byte) []string {
	var tests, packages []string
	failedPackageTests := map[string]bool{}
	scanner := bufio.NewScanner(bytes.NewReader(out))
	scanner.Buffer(make([]byte, 1024*1024), 16*1024*1024)
	for scanner.Scan() {
		var event testEvent
		if json.Unmarshal(scanner.Bytes(), &event) != nil || event.Action != "fail" {
			continue
		}
		short := path.Base(event.Package)
		if event.Test != "" {
			if strings.Contains(event.Test, "/") {
				continue
			}
			tests = append(tests, short+"."+event.Test)
			failedPackageTests[event.Package] = true
			continue
		}
		packages = append(packages, event.Package)
	}
	for _, pkg := range packages {
		if !failedPackageTests[pkg] {
			tests = append(tests, path.Base(pkg)+".<package>")
		}
	}
	return tests
}

func testsWithAction(out []byte, action string) []string {
	var tests []string
	scanner := bufio.NewScanner(bytes.NewReader(out))
	scanner.Buffer(make([]byte, 1024*1024), 16*1024*1024)
	for scanner.Scan() {
		var event testEvent
		if json.Unmarshal(scanner.Bytes(), &event) != nil || event.Action != action || event.Test == "" ||
			strings.Contains(event.Test, "/") {
			continue
		}
		tests = append(tests, path.Base(event.Package)+"."+event.Test)
	}
	return tests
}

func firstFailureOutput(out []byte, test string) string {
	name := test[strings.LastIndex(test, ".")+1:]
	var lines []string
	scanner := bufio.NewScanner(bytes.NewReader(out))
	scanner.Buffer(make([]byte, 1024*1024), 16*1024*1024)
	for scanner.Scan() {
		var event testEvent
		if json.Unmarshal(scanner.Bytes(), &event) != nil || event.Action != "output" || event.Test != name {
			continue
		}
		text := strings.TrimSpace(event.Output)
		if text == "" || strings.HasPrefix(text, "=== ") || strings.HasPrefix(text, "--- FAIL") {
			continue
		}
		lines = append(lines, text)
		if len(lines) >= 3 {
			break
		}
	}
	return tail([]byte(strings.Join(lines, " | ")), 600)
}

func tail(out []byte, limit int) string {
	text := strings.TrimSpace(string(out))
	if len(text) > limit {
		text = "..." + text[len(text)-limit:]
	}
	return text
}

// Report is the JSON result file.
type Report struct {
	Schema   string         `json:"schema"`
	Started  string         `json:"started"`
	Finished string         `json:"finished"`
	HasDSN   bool           `json:"has_postgresql_dsn"`
	Suites   []Suite        `json:"suites"`
	Control  MutantResult   `json:"control"`
	Mutants  []MutantResult `json:"mutants"`
}

// SuiteVerdict returns the verdict of suite on a mutant result.
func SuiteVerdict(result MutantResult, suite string) string {
	for _, item := range result.Suites {
		if item.Suite == suite {
			return item.Verdict
		}
	}
	return ""
}

// Markdown renders the human-readable tables.
func Markdown(report Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Mutation run %s\n\n", report.Started)
	fmt.Fprintf(&b, "PostgreSQL DSN available: %v. Verdicts: K=killed, T=timeout, .=passed (mutant not detected), "+
		"u=unreachable (mutated package outside the suite's dependency closure), n=not run.\n\n", report.HasDSN)
	b.WriteString("| mutant | category | function |")
	for _, suite := range report.Suites {
		b.WriteString(" " + suite.ID + " |")
	}
	b.WriteString(" status | first killer / test |\n|---|---|---|")
	for range report.Suites {
		b.WriteString("---|")
	}
	b.WriteString("---|---|\n")
	symbol := map[string]string{Killed: "K", TimedOut: "T", Passed: ".", Unreachable: "u", NotRun: "n", "": "-"}
	for _, result := range report.Mutants {
		fmt.Fprintf(&b, "| %s | %s | %s |", result.ID, result.Category, result.Function)
		for _, suite := range report.Suites {
			fmt.Fprintf(&b, " %s |", symbol[SuiteVerdict(result, suite.ID)])
		}
		fmt.Fprintf(&b, " %s | %s %s |\n", result.Status, result.FirstKiller, result.FirstTest)
	}
	b.WriteString("\n## Detection rate per suite (non-stillborn mutants)\n\n| suite | killed | of | rate |\n|---|---|---|---|\n")
	live := 0
	for _, result := range report.Mutants {
		if result.Status != Stillborn {
			live++
		}
	}
	for _, suite := range report.Suites {
		killed := 0
		for _, result := range report.Mutants {
			if result.Status == Stillborn {
				continue
			}
			if verdict := SuiteVerdict(result, suite.ID); verdict == Killed || verdict == TimedOut {
				killed++
			}
		}
		fmt.Fprintf(&b, "| %s | %d | %d | %s |\n", suite.ID, killed, live, pct(killed, live))
	}
	b.WriteString("\n## Status per category\n\n| category | live | killed by an oracle | unit only | survived | stillborn |\n|---|---|---|---|---|---|\n")
	type counts struct{ live, oracle, unit, survived, stillborn int }
	byCategory := map[string]*counts{}
	var categories []string
	for _, result := range report.Mutants {
		item := byCategory[result.Category]
		if item == nil {
			item = &counts{}
			byCategory[result.Category] = item
			categories = append(categories, result.Category)
		}
		switch result.Status {
		case Stillborn:
			item.stillborn++
			continue
		case KilledByOracle:
			item.oracle++
		case KilledUnitOnly:
			item.unit++
		case Survived:
			item.survived++
		}
		item.live++
	}
	sort.Strings(categories)
	total := counts{}
	for _, category := range categories {
		item := byCategory[category]
		fmt.Fprintf(&b, "| %s | %d | %d | %d | %d | %d |\n", category, item.live, item.oracle, item.unit, item.survived, item.stillborn)
		total.live += item.live
		total.oracle += item.oracle
		total.unit += item.unit
		total.survived += item.survived
		total.stillborn += item.stillborn
	}
	fmt.Fprintf(&b, "| **total** | %d | %d (%s) | %d | %d | %d |\n", total.live, total.oracle, pct(total.oracle, total.live),
		total.unit, total.survived, total.stillborn)
	return b.String()
}

func pct(part, whole int) string {
	if whole == 0 {
		return "n/a"
	}
	return fmt.Sprintf("%.1f%%", 100*float64(part)/float64(whole))
}
