// Command mutation runs the accounting mutation campaign of
// evaluation/mutation: every catalogued mutant is applied to a scratch copy of
// the tree and checked against the paper's correctness suites.
//
// PostgreSQL-backed suites run only when both CONTROL_TEST_POSTGRES_DSN and
// BUSINESS_TEST_POSTGRES_DSN are set (as for make eval-exposure); otherwise
// they are recorded as not_run.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"taskbound.local/agent-data-gateway/evaluation/mutation"
)

const modulePath = "taskbound.local/agent-data-gateway"

// rq3Integration is the exact test set that evaluation/run-exposure.sh runs
// for the RQ3 PostgreSQL integration (without -race here, to bound runtime).
const rq3Integration = "^(TestDelegatedTasksShareRootAccountingState|TestConcurrentTaskFamilySettlementCannotOverspend|" +
	"TestRelationalOnlinePathAgainstPostgreSQL|TestRelationalGatewayEndToEndAgainstPostgreSQL|" +
	"TestExposureV3ChargesDistinctZeroResultPredicates)$"

// E4b oracle tests (tests only; no production code).
const (
	v5SettlementOracle = "TestV5RootFamilyRandomSequencesConserveExactNovelty"
	v5DerivationOracle = "TestV5DerivationOracleGeneratedPlans"
	normalFormIdentity = "^(TestNormalFormIdentityCoverageDistinguishesEveryComponent|" +
		"TestNormalFormIdentityCoverageEquatesListedRewrites|TestNormalFormIdentityCoverageJoinGraph|" +
		"TestV5SemanticReplayKeySeparatesPages)$"
	e4bOracleTests = "^(" + v5SettlementOracle + "|" + v5DerivationOracle + "|TestNormalFormIdentityCoverageDistinguishesEveryComponent|" +
		"TestNormalFormIdentityCoverageEquatesListedRewrites|TestNormalFormIdentityCoverageJoinGraph|" +
		"TestV5SemanticReplayKeySeparatesPages)$"
)

func suites(timeout time.Duration) []mutation.Suite {
	probe := func(id, label, test string) mutation.Suite {
		return mutation.Suite{ID: id, Label: label, Oracle: true, GoTestJSON: true, Timeout: timeout,
			Packages: []string{"./evaluation/exposure"},
			Command: []string{"go", "test", "-count=1", "-json", "-tags", "mutationprobe",
				"-run", "^" + test + "$", "./evaluation/exposure"}}
	}
	return []mutation.Suite{
		probe("rq1", "RQ1 oracle (24 cases vs exposureoracle)", "TestMutationProbeRQ1"),
		probe("rq2", "RQ2 rewrite/charge invariance", "TestMutationProbeRQ2"),
		probe("rq3", "RQ3 conservation + outcome probing", "TestMutationProbeRQ3"),
		{ID: "rq3pg", Label: "RQ3 PostgreSQL integration (5 tests)", Oracle: true, GoTestJSON: true, NeedsDSN: true,
			Timeout:  timeout,
			Packages: []string{"./internal/control", "./internal/gateway"},
			Command:  []string{"go", "test", "-count=1", "-json", "-run", rq3Integration, "./internal/control", "./internal/gateway"}},
		{ID: "generated", Label: "generated-plan differential (5,000 plans)", Oracle: true, Timeout: timeout,
			Packages: []string{"./evaluation/cmd/generated-algebra"},
			Command:  []string{"go", "run", "./evaluation/cmd/generated-algebra", "-out", os.DevNull}},
		{ID: "campaign", Label: "campaign oracle package (finalv5oracle, no deployment)", Oracle: true, GoTestJSON: true,
			Timeout:  timeout,
			Packages: []string{"./evaluation/finalv5oracle"},
			Command:  []string{"go", "test", "-count=1", "-json", "./evaluation/finalv5oracle"}},
		// E4b oracle suites (added after the first campaign; the columns above
		// are unchanged so the first run stays reproducible).
		{ID: "v5settle", Label: "E4b V5 settlement oracle (random families vs plain-set model)", Oracle: true, GoTestJSON: true,
			NeedsDSN: true, Timeout: timeout, Packages: []string{"./internal/control"},
			Command: []string{"go", "test", "-count=1", "-json", "-run", "^" + v5SettlementOracle + "$", "./internal/control"}},
		{ID: "v5derive", Label: "E4b V5 derivation oracle (ordinal sink vs generated reference)", Oracle: true, GoTestJSON: true,
			Timeout: timeout, Packages: []string{"./internal/gateway"},
			Command: []string{"go", "test", "-count=1", "-json", "-run", "^" + v5DerivationOracle + "$", "./internal/gateway"}},
		{ID: "nfident", Label: "E4b normal-form identity coverage + V5 replay-key pages", Oracle: true, GoTestJSON: true,
			Timeout: timeout, Packages: []string{"./internal/queryplan", "./internal/gateway"},
			Command: []string{"go", "test", "-count=1", "-json", "-run", normalFormIdentity, "./internal/queryplan", "./internal/gateway"}},
		// The unit column excludes the E4b oracle tests, so it keeps meaning
		// "the package's pre-existing tests".
		{ID: "unit", Label: "unit tests of the mutated package", GoTestJSON: true, Timeout: timeout, UnitOfMutant: true,
			Command: []string{"go", "test", "-count=1", "-json", "-skip", e4bOracleTests}},
	}
}

func main() {
	root := flag.String("root", ".", "repository root (read only)")
	scratch := flag.String("scratch", filepath.Join(os.TempDir(), "factgate-mutation-scratch"), "scratch tree (recreated)")
	out := flag.String("out", "evaluation/mutation/results", "output directory for results.json and results.md")
	only := flag.String("only", "", "comma-separated mutant ids (default: all)")
	suiteFilter := flag.String("suites", "", "comma-separated suite ids (default: all)")
	timeout := flag.Duration("timeout", 8*time.Minute, "per-suite timeout")
	merge := flag.String("merge", "", "comma-separated results.json files to merge into -out (later files win); runs nothing")
	flag.Parse()
	if *merge != "" {
		mergeReports(strings.Split(*merge, ","), *out, suites(*timeout))
		return
	}

	absRoot, err := filepath.Abs(*root)
	if err != nil {
		fail(err)
	}
	dir := filepath.Join(absRoot, "evaluation", "mutation")
	catalogue, err := mutation.LoadCatalogue(dir)
	if err != nil {
		fail(err)
	}
	mutants := catalogue.Mutants
	if *only != "" {
		wanted := set(*only)
		mutants = mutants[:0:0]
		for _, mutant := range catalogue.Mutants {
			if wanted[mutant.ID] {
				mutants = append(mutants, mutant)
			}
		}
	}
	selected := suites(*timeout)
	if *suiteFilter != "" {
		wanted := set(*suiteFilter)
		filtered := selected[:0:0]
		for _, suite := range selected {
			if wanted[suite.ID] {
				filtered = append(filtered, suite)
			}
		}
		selected = filtered
	}
	absOut, err := filepath.Abs(*out)
	if err != nil {
		fail(err)
	}
	cfg := mutation.Config{
		Root: absRoot, Scratch: *scratch, ModulePath: modulePath, Suites: selected,
		Probes: map[string]string{
			"evaluation/exposure/zz_mutation_probe_test.go": "evaluation/mutation/probes/exposure_probe_test.go",
		},
		Env:    []string{"GOMAXPROCS=6", "GOFLAGS=-p=3"},
		HasDSN: os.Getenv("CONTROL_TEST_POSTGRES_DSN") != "" && os.Getenv("BUSINESS_TEST_POSTGRES_DSN") != "",
		LogDir: filepath.Join(absOut, "logs"), BuildTarget: []string{"./internal/...", "./evaluation/exposure/...", "./evaluation/generatedalgebra/..."},
		Log: func(format string, args ...any) { fmt.Fprintf(os.Stderr, format+"\n", args...) },
	}
	report, runErr := mutation.Run(context.Background(), cfg, dir, mutants)
	writeReport(report, absOut)
	_ = os.RemoveAll(*scratch)
	if runErr != nil {
		fail(runErr)
	}
	fmt.Print(mutation.Markdown(report))
}

func mergeReports(files []string, out string, order []mutation.Suite) {
	var reports []mutation.Report
	for _, file := range files {
		raw, err := os.ReadFile(strings.TrimSpace(file))
		if err != nil {
			fail(err)
		}
		var report mutation.Report
		if err := json.Unmarshal(raw, &report); err != nil {
			fail(err)
		}
		reports = append(reports, report)
	}
	writeReport(mutation.Merge(order, reports...), out)
}

func writeReport(report mutation.Report, out string) {
	if err := os.MkdirAll(out, 0o755); err != nil {
		fail(err)
	}
	encoded, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		fail(err)
	}
	if err := os.WriteFile(filepath.Join(out, "results.json"), append(encoded, '\n'), 0o644); err != nil {
		fail(err)
	}
	if err := os.WriteFile(filepath.Join(out, "results.md"), []byte(mutation.Markdown(report)), 0o644); err != nil {
		fail(err)
	}
}

func set(list string) map[string]bool {
	result := map[string]bool{}
	for _, item := range strings.Split(list, ",") {
		if item = strings.TrimSpace(item); item != "" {
			result[item] = true
		}
	}
	return result
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "mutation:", err)
	os.Exit(1)
}
