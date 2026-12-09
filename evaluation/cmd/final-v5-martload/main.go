// Command final-v5-martload measures E5 on the synthetic reporting mart:
// (a) whether the query shapes of a reporting assistant's tools are admitted
// by the Gateway and answer exactly what direct SQL answers, and (b) a budget
// curve: as the Dependency (or Outcome) budget is swept, how many legitimate
// analyst tasks complete and how much of the mart a whole-mart sweep obtains
// before it is refused. Pilot class, standalone, not registered anywhere.
//
//	final-v5-martload -months 23 -grain block -phases admission,budget -bin DIR -out DIR
//	final-v5-martload -table DIR     # Markdown tables of every record in DIR
//
// One run: its own control and business PostgreSQL and object store
// (containers wpe5-*), mart-v1 (narrow) extended by extend.sql with three
// finer dimensions, a fourth measure and a status relation; two publications
// through evaluation/internal/finalv5mart (metrics Product at the requested
// grain, status Product at row grain); snapshot-index and the sidecar
// installer; oa-demo and the production Gateway as host processes in cgroups
// (evaluation/internal/martstack). Every task is obtained through
// request_data_task and the OA. Every charged Dependency count is checked
// against an independent SQL count (ledger.go); every admitted result is
// compared row by row with the same SQL run directly on the business
// relation (compare.go).
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"taskbound.local/agent-data-gateway/evaluation/internal/finalv5mart"
	"taskbound.local/agent-data-gateway/evaluation/internal/martstack"
)

// Everything this tool creates is named wpe5-*: containers (wpe5-<arm>-*),
// the cgroup subtree (leaves <name>-<arm>), and the run directory, so runs of
// different arms can share the host when given different -port-base values.
const (
	containerPrefix = "wpe5-"
	cgroupRoot      = "/sys/fs/cgroup/wpe5"
	sourceName      = "mart_src"
	datasourceID    = "taskgate-final-v5-mart"
	database        = "mart"
	budgetName      = "final-v5-martload-v1"
	metricsNS       = "final_v5.mart_e5"
	statusNS        = "final_v5.mart_e5_status"
	gib             = int64(1 << 30)
	generousRelease = int64(1_000_000_000)
	generousDep     = int64(1_000_000_000_000)
	generousOutcome = int64(1_000_000)
)

type options struct {
	months                    int
	grain                     string
	phases                    map[string]bool
	depGrid, outcomeGrid      []float64
	releaseGrid               []float64
	binDir, outDir, workDir   string
	repo                      string
	timeout                   time.Duration
	gatewayMemory, compileMem int64
	keep                      bool
	tasks                     string
	parallel                  int
	portBase                  int
	settlementTimeout         string
	class                     string
}

func main() {
	var opts options
	var table, phases, depGrid, outcomeGrid, releaseGrid string
	flag.IntVar(&opts.months, "months", 1, "monthly partitions (1..23)")
	flag.StringVar(&opts.grain, "grain", "block", "grain of the metrics Product: row or block")
	flag.StringVar(&phases, "phases", "admission", "comma list: admission, budget")
	flag.StringVar(&opts.class, "class", "pilot", "TASKGATE_EXPERIMENT_CLASS of the Gateway: pilot, or publication (the sealed martload segment)")
	flag.StringVar(&depGrid, "dependency-grid", "0.01,0.02,0.05,0.1,0.2,0.4,0.7,1", "Dependency budgets as fractions of the mart's facts")
	flag.StringVar(&outcomeGrid, "outcome-grid", "", "Outcome budgets (absolute facts) for the Outcome-binding sweep")
	flag.StringVar(&releaseGrid, "release-grid", "", "Release budgets (absolute facts) for the Release-binding sweep")
	flag.StringVar(&opts.tasks, "tasks", "", "budget phase: comma list of task ids to run (default all)")
	flag.StringVar(&opts.settlementTimeout, "settlement-timeout", "120s", "GATEWAY_SETTLEMENT_TIMEOUT for the Gateway (empty: the Gateway's default, 5s)")
	flag.IntVar(&opts.portBase, "port-base", 25581, "first of five consecutive 127.0.0.1 ports (control, business, object, OA, Gateway)")
	flag.IntVar(&opts.parallel, "parallel", 6, "budget phase: tasks run concurrently at one budget point (each under its own data task)")
	flag.StringVar(&opts.binDir, "bin", "", "directory with gateway, oa-demo, snapshot-index, snapshot-sidecar-install binaries")
	flag.StringVar(&opts.outDir, "out", "", "directory for the JSON record and logs")
	flag.StringVar(&opts.repo, "repo", ".", "repository root")
	flag.DurationVar(&opts.timeout, "timeout", 3*time.Hour, "run timeout")
	flag.Int64Var(&opts.gatewayMemory, "gateway-memory", 64*gib, "Gateway cgroup memory.max")
	flag.Int64Var(&opts.compileMem, "compiler-memory", 80*gib, "snapshot-index / installer cgroup memory.max")
	flag.BoolVar(&opts.keep, "keep", false, "keep containers and bundles (debugging)")
	flag.StringVar(&table, "table", "", "print the tables of every *.json record in this directory and exit")
	flag.Parse()
	if table != "" {
		if err := printTables(table); err != nil {
			fmt.Fprintln(os.Stderr, "final-v5-martload:", err)
			os.Exit(1)
		}
		return
	}
	opts.phases = map[string]bool{}
	for _, phase := range strings.Split(phases, ",") {
		opts.phases[strings.TrimSpace(phase)] = true
	}
	var err error
	if opts.depGrid, err = parseGrid(depGrid); err == nil {
		if opts.outcomeGrid, err = parseGrid(outcomeGrid); err == nil {
			opts.releaseGrid, err = parseGrid(releaseGrid)
		}
	}
	if err != nil || (opts.grain != "row" && opts.grain != "block") || opts.months < 1 || opts.months > 23 ||
		opts.binDir == "" || opts.outDir == "" || (opts.class != "pilot" && opts.class != "publication") {
		flag.Usage()
		os.Exit(2)
	}
	armID := fmt.Sprintf("%s-m%d", opts.grain, opts.months)
	opts.workDir = filepath.Join(opts.outDir, "work-"+armID)
	rec := run(opts, armID)
	encoded, _ := json.MarshalIndent(rec, "", "  ")
	path := filepath.Join(opts.outDir, "e5-"+armID+".json")
	if err := os.WriteFile(path, append(encoded, '\n'), 0o640); err != nil {
		fmt.Fprintln(os.Stderr, "final-v5-martload: write record:", err)
		os.Exit(1)
	}
	fmt.Printf("record=%s status=%s phase=%s\n", path, rec.Outcome.Status, rec.Outcome.Phase)
}

func parseGrid(text string) ([]float64, error) {
	var out []float64
	for _, item := range strings.Split(text, ",") {
		if item = strings.TrimSpace(item); item == "" {
			continue
		}
		value, err := strconv.ParseFloat(item, 64)
		if err != nil || value <= 0 {
			return nil, fmt.Errorf("bad grid value %q", item)
		}
		out = append(out, value)
	}
	return out, nil
}

type runner struct {
	opts      options
	armID     string
	rec       *record
	stack     *martstack.Stack
	pool      *pgxpool.Pool
	gateway   *martstack.Process
	oa        *martstack.Process
	logs      string
	cal       calendar
	metrics   finalv5mart.Spec
	status    finalv5mart.Spec
	grain     finalv5mart.Grain
	schema    string
	digests   map[string]map[string]string
	counter   *unitCounter
	requestNo atomic.Int64
	restarts  int
}

func run(opts options, armID string) *record {
	rec := &record{Schema: recordSchema, Experiment: "e5-mart-workload", Class: opts.class, ArmID: armID, Months: opts.months,
		Grain: opts.grain, StartedAt: time.Now().UTC(), Host: hostFacts(), Dataset: map[string]string{},
		Phases: map[string]float64{}, Bundle: map[string]int64{}, Shapes: shapeNames}
	rec.GitCommit = strings.TrimSpace(output("git", "-C", opts.repo, "rev-parse", "HEAD"))
	r := &runner{opts: opts, armID: armID, rec: rec, logs: filepath.Join(opts.outDir, "logs-"+armID),
		cal: calendar{months: opts.months}, grain: finalv5mart.Grain(opts.grain), digests: map[string]map[string]string{}}
	base := opts.portBase
	r.stack = &martstack.Stack{Prefix: containerPrefix + armID + "-", CgroupRoot: cgroupRoot, CgroupSuffix: "-" + armID,
		Ports: martstack.Ports{Control: base, Business: base + 1, Object: base + 2, OA: base + 3, Gateway: base + 4},
		Repo:  opts.repo, Database: database, DatasourceID: datasourceID, Secrets: martstack.NewSecrets(),
		BusinessInitSQL: filepath.Join(opts.repo, "evaluation/cmd/final-v5-grain/business-init.sql")}
	r.metrics = finalv5mart.Spec{SourceRelation: metricsSource, FrozenRelation: "reporting.e5_mart_frozen",
		BlockRelation: "reporting.e5_mart_blocks", Fields: metricsFields(),
		RowKey:   []string{"order_month", "region", "channel", "account_type", "segment"},
		BlockKey: []string{"order_month", "region", "channel", "account_type"}, Scopes: []string{scopeColumn},
		Placeholder: finalv5mart.Placeholder, Owner: finalv5mart.SnapshotOwner, Reader: finalv5mart.GatewayReader}
	r.status = finalv5mart.Spec{SourceRelation: statusSource, FrozenRelation: "reporting.e5_status_frozen",
		BlockRelation: "reporting.e5_status_blocks", Fields: statusFields(), RowKey: []string{"order_month"},
		BlockKey: []string{"order_month"}, Scopes: []string{scopeColumn}, Placeholder: finalv5mart.Placeholder,
		Owner: finalv5mart.SnapshotOwner, Reader: finalv5mart.GatewayReader}
	rec.MetricsFields = len(r.metrics.Fields)
	rec.SettlementTimeout = opts.settlementTimeout
	if rec.SettlementTimeout == "" {
		rec.SettlementTimeout = "gateway default"
	}
	signalled, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(signalled, opts.timeout)
	defer cancel()
	started := time.Now()
	phase, err := r.execute(ctx)
	rec.Outcome.ElapsedSeconds = time.Since(started).Seconds()
	rec.GatewayRestarts = r.restarts
	if err != nil {
		rec.Outcome.Status, rec.Outcome.Phase, rec.Outcome.Error = "fail", phase, martstack.Tail(err.Error(), 4000)
	} else {
		rec.Outcome.Status = "pass"
	}
	r.cleanup()
	return rec
}

func metricsFields() []finalv5mart.Field {
	return []finalv5mart.Field{
		{Name: "order_month", Type: "date"}, {Name: "region", Type: "text"}, {Name: "channel", Type: "text"},
		{Name: "account_type", Type: "text"}, {Name: "segment", Type: "text"}, {Name: "tenure_band", Type: "text"},
		{Name: "value_band", Type: "text"}, {Name: "cohort_flag", Type: "text"}, {Name: "department", Type: "text"},
		{Name: "measure_1", Type: "bigint"}, {Name: "measure_2", Type: "numeric"}, {Name: "measure_3", Type: "bigint"},
		{Name: "measure_4", Type: "bigint"},
	}
}

func statusFields() []finalv5mart.Field {
	return []finalv5mart.Field{
		{Name: "order_month", Type: "date"}, {Name: "load_status", Type: "text"}, {Name: "row_count", Type: "bigint"},
		{Name: "block_count", Type: "bigint"}, {Name: "loaded_at", Type: "timestamp without time zone"},
		{Name: "department", Type: "text"},
	}
}

func (r *runner) execute(ctx context.Context) (string, error) {
	for _, dir := range []string{r.logs, r.opts.workDir} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return "setup", err
		}
	}
	steps := []struct {
		name string
		run  func(context.Context) error
	}{
		{"infrastructure", r.stack.Infrastructure},
		{"dataset", r.dataset},
		{"publish", r.publish},
		{"compile", r.compile},
		{"install", r.install},
		{"gateway_start", r.startServices},
	}
	if r.opts.phases["admission"] {
		steps = append(steps, struct {
			name string
			run  func(context.Context) error
		}{"admission", r.admission})
	}
	if r.opts.phases["budget"] {
		steps = append(steps, struct {
			name string
			run  func(context.Context) error
		}{"budget", r.budget})
	}
	for _, step := range steps {
		started := time.Now()
		fmt.Printf("== %s %s\n", r.armID, step.name)
		err := step.run(ctx)
		r.rec.Phases[step.name] = time.Since(started).Seconds()
		if err != nil {
			return step.name, err
		}
	}
	return "", nil
}

func (r *runner) dataset(ctx context.Context) error {
	datasets := filepath.Join(r.opts.repo, "evaluation/final-v5-wsl2/sql/datasets")
	pass := r.stack.Secrets["postgres"]
	port := r.stack.Ports.Business
	if _, err := martstack.PSQL(ctx, port, pass, database, "-v", "months="+strconv.Itoa(r.opts.months), "-v", "wide=off",
		"-f", filepath.Join(datasets, "mart-v1-generate.sql")); err != nil {
		return err
	}
	probe, err := martstack.PSQL(ctx, port, pass, database, "-At", "-F", "|", "-f", filepath.Join(datasets, "mart-v1-probe.sql"))
	if err != nil {
		return err
	}
	r.rec.Dataset["mart_v1_probe"] = strings.TrimSpace(probe)
	extend := filepath.Join(r.opts.repo, "evaluation/cmd/final-v5-martload/extend.sql")
	printed, err := martstack.PSQL(ctx, port, pass, database, "-At", "-F", "|", "-f", extend)
	if err != nil {
		return err
	}
	lines := strings.Split(strings.TrimSpace(printed), "\n")
	values := strings.Split(strings.TrimSpace(lines[len(lines)-1]), "|")
	names := []string{"rows", "blocks", "sum_measure_4", "row_checksum", "status_rows", "fingerprint"}
	if len(values) != len(names) {
		return fmt.Errorf("extend.sql printed %q", printed)
	}
	for index, name := range names {
		r.rec.Dataset["e5_"+name] = values[index]
	}
	r.rec.Dataset["generator"] = "evaluation/final-v5-wsl2/sql/datasets/mart-v1-generate.sql + evaluation/cmd/final-v5-martload/extend.sql"
	r.rec.Dataset["generator_sha256"] = fileSHA256(filepath.Join(datasets, "mart-v1-generate.sql"))
	r.rec.Dataset["extend_sha256"] = fileSHA256(extend)
	rows, _ := strconv.ParseInt(values[0], 10, 64)
	blocks, _ := strconv.ParseInt(values[1], 10, 64)
	r.rec.MetricsUnits = blocks
	if r.grain == finalv5mart.GrainRow {
		r.rec.MetricsUnits = rows
	}
	r.rec.MartFacts = r.rec.MetricsUnits * int64(1+len(r.metrics.Fields))
	return nil
}

func (r *runner) publish(ctx context.Context) error {
	pool, err := pgxpool.New(ctx, r.stack.SuperDSN())
	if err != nil {
		return err
	}
	r.pool = pool
	r.counter = &unitCounter{pool: pool, block: r.grain == finalv5mart.GrainBlock, cache: map[string][]string{}}
	db := finalv5mart.Postgres{Pool: pool}
	if err := finalv5mart.Publish(ctx, db, r.metrics, r.grain); err != nil {
		return fmt.Errorf("metrics publication: %w", err)
	}
	return finalv5mart.Publish(ctx, db, r.status, finalv5mart.GrainRow)
}

// publication names
func (r *runner) metricsNames() finalv5mart.Names {
	slug := strings.ReplaceAll(r.armID, "-", "_")
	return finalv5mart.Names{Product: metricsProduct, Namespace: metricsNS, Publication: "final-v5-martload-" + r.armID + "-v1",
		Sidecar: "taskgate_ordinal.e5_mart_" + slug + "_v1", Snapshot: "final-v5-martload-" + r.armID + "-2026-v1"}
}

func (r *runner) statusNames() finalv5mart.Names {
	months := fmt.Sprintf("m%d", r.opts.months)
	return finalv5mart.Names{Product: statusProduct, Namespace: statusNS, Publication: "final-v5-martload-status-" + months + "-v1",
		Sidecar: "taskgate_ordinal.e5_status_" + months + "_v1", Snapshot: "final-v5-martload-status-" + months + "-2026-v1"}
}

func (r *runner) bundleDir() string { return filepath.Join(r.opts.workDir, "bundles") }

func (r *runner) inputPath(names finalv5mart.Names) string {
	return filepath.Join(r.opts.workDir, names.Publication+".input.json")
}

func (r *runner) compile(ctx context.Context) error {
	placeholder := map[string]string{"manifest_digest": strings.Repeat("1", 64), "sidecar_digest": strings.Repeat("2", 64),
		"dictionary_digest": strings.Repeat("3", 64)}
	r.digests = map[string]map[string]string{r.metricsNames().Publication: placeholder, r.statusNames().Publication: placeholder}
	schemaPath := filepath.Join(r.opts.workDir, "catalog.schema.yaml")
	if err := os.WriteFile(schemaPath, []byte(r.catalogYAML(strings.Repeat("0", 64), "schema",
		facts{generousRelease, generousDep, generousOutcome})), 0o640); err != nil {
		return err
	}
	digest, err := r.stack.SchemaDigest(ctx, schemaPath)
	if err != nil {
		return fmt.Errorf("schema digest: %w", err)
	}
	r.schema = digest
	r.rec.Dataset["schema_digest"] = digest
	_ = os.RemoveAll(r.bundleDir())
	if err := os.MkdirAll(r.bundleDir(), 0o750); err != nil {
		return err
	}
	for _, item := range []struct {
		spec  finalv5mart.Spec
		grain finalv5mart.Grain
		names finalv5mart.Names
	}{{r.metrics, r.grain, r.metricsNames()}, {r.status, finalv5mart.GrainRow, r.statusNames()}} {
		input, err := finalv5mart.SnapshotInputNamed(item.spec, item.grain, item.names, sourceName, datasourceID, digest)
		if err != nil {
			return err
		}
		encoded, _ := json.MarshalIndent(input, "", "  ")
		if err := os.WriteFile(r.inputPath(item.names), encoded, 0o640); err != nil {
			return err
		}
		logPath := filepath.Join(r.logs, "snapshot-index-"+item.names.Publication+".log")
		peak, err := r.measured(ctx, "compile", []string{"SNAPSHOT_POSTGRES_DSN=" + r.stack.ReaderDSN()}, logPath,
			filepath.Join(r.opts.binDir, "snapshot-index"), "-input", r.inputPath(item.names), "-output-dir", r.bundleDir())
		if peak > r.rec.CompilePeakRSS {
			r.rec.CompilePeakRSS = peak
		}
		if err != nil {
			return fmt.Errorf("snapshot-index %s: %w: %s", item.names.Publication, err, martstack.LogTail(logPath))
		}
		printed, _ := os.ReadFile(logPath)
		digests := map[string]string{}
		for _, match := range regexp.MustCompile(`(?m)^(\w+_digest)=([0-9a-f]{64})$`).FindAllStringSubmatch(string(printed), -1) {
			digests[match[1]] = match[2]
		}
		if digests["manifest_digest"] == "" || digests["sidecar_digest"] == "" || digests["dictionary_digest"] == "" {
			return errors.New("snapshot-index did not print the publication digests")
		}
		r.digests[item.names.Publication] = digests
	}
	total, files := martstack.DirBytes(r.bundleDir())
	r.rec.Bundle["total"] = total
	for name, size := range files {
		if strings.HasSuffix(name, ".hot.tgord") {
			r.rec.Bundle[name] = size
		}
	}
	return nil
}

// measured runs one offline binary to completion in its own cgroup and
// returns its peak RSS (GNU time).
func (r *runner) measured(ctx context.Context, name string, env []string, logPath, binary string, args ...string) (int64, error) {
	group, err := martstack.NewCgroup(cgroupRoot, name+"-"+r.armID, r.opts.compileMem)
	if err != nil {
		return 0, err
	}
	defer group.Remove()
	timeFile := logPath + ".maxrss"
	_ = os.Remove(timeFile)
	proc, err := martstack.StartProcess(ctx, group, env, logPath, "/usr/bin/time",
		append([]string{"-f", "%M", "-o", timeFile, binary}, args...)...)
	if err != nil {
		return 0, err
	}
	waitErr := proc.Wait(ctx)
	var peak int64
	if raw, readErr := os.ReadFile(timeFile); readErr == nil {
		lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
		if kib, parseErr := strconv.ParseInt(strings.TrimSpace(lines[len(lines)-1]), 10, 64); parseErr == nil {
			peak = kib * 1024
		}
	}
	if waitErr != nil && group.Events()["oom_kill"] > 0 {
		return peak, fmt.Errorf("OOM-killed at cgroup memory.max=%d (%w)", r.opts.compileMem, waitErr)
	}
	return peak, waitErr
}

func (r *runner) install(ctx context.Context) error {
	logPath := filepath.Join(r.logs, "snapshot-sidecar-install.log")
	_, err := r.measured(ctx, "install", []string{"SNAPSHOT_INSTALL_POSTGRES_DSN=" + r.stack.SuperDSN()}, logPath,
		filepath.Join(r.opts.binDir, "snapshot-sidecar-install"), "-artifact-dir", r.bundleDir(),
		"-input", r.inputPath(r.metricsNames()), "-input", r.inputPath(r.statusNames()))
	if err != nil {
		return fmt.Errorf("snapshot-sidecar-install: %w: %s", err, martstack.LogTail(logPath))
	}
	return nil
}

func (r *runner) startServices(ctx context.Context) error {
	var err error
	if r.oa, err = r.stack.StartOA(ctx, r.opts.binDir, r.logs); err != nil {
		return err
	}
	if err := r.startGateway(ctx, "admission", facts{generousRelease, generousDep, generousOutcome}); err != nil {
		return err
	}
	time.Sleep(2 * time.Second)
	r.rec.GatewayRSS, _, _ = r.gateway.Memory()
	return nil
}

// startGateway (re)starts the Gateway on a Catalog whose one budget profile
// has the given exposure limits.
func (r *runner) startGateway(ctx context.Context, label string, limits facts) error {
	if r.gateway != nil {
		r.gateway.Stop()
		r.gateway.Group.Remove()
		r.restarts++
	}
	path := filepath.Join(r.opts.workDir, "catalog-"+label+".yaml")
	if err := os.WriteFile(path, []byte(r.catalogYAML(r.schema, label, limits)), 0o640); err != nil {
		return err
	}
	temp := filepath.Join(r.opts.workDir, "gateway-tmp")
	if err := os.MkdirAll(temp, 0o700); err != nil {
		return err
	}
	group, err := martstack.NewCgroup(cgroupRoot, "gateway-"+r.armID, r.opts.gatewayMemory)
	if err != nil {
		return err
	}
	logPath := filepath.Join(r.logs, "gateway.log")
	var extra []string
	if r.opts.settlementTimeout != "" {
		extra = append(extra, "GATEWAY_SETTLEMENT_TIMEOUT="+r.opts.settlementTimeout)
	}
	// martstack sets TASKGATE_EXPERIMENT_CLASS=pilot; the run's class comes
	// last and wins (os/exec keeps the last value of a duplicated key).
	extra = append(extra, "TASKGATE_EXPERIMENT_CLASS="+r.opts.class)
	r.gateway, err = martstack.StartProcess(ctx, group, r.stack.GatewayEnv(path, r.bundleDir(), temp, extra...), logPath,
		filepath.Join(r.opts.binDir, "gateway"))
	if err != nil {
		return err
	}
	return r.stack.WaitReady(ctx, r.gateway, logPath)
}

func (r *runner) catalogYAML(schemaDigest, label string, limits facts) string {
	fields := func(spec finalv5mart.Spec) string {
		var out strings.Builder
		for _, field := range spec.Fields {
			fmt.Fprintf(&out, "        - name: %s\n          type: %s\n          description: synthetic %s column\n", field.Name, field.Type, field.Name)
			if field.Type == "text" {
				out.WriteString("          collation: en_US.utf8\n          collation_version: \"2.36\"\n")
			}
		}
		return out.String()
	}
	publication := func(names finalv5mart.Names) string {
		digests := r.digests[names.Publication]
		return fmt.Sprintf(`    - name: %s
      source: %s
      source_namespace: %s
      snapshot: %s
      ordinal_sidecar: %s
      sidecar_digest: %s
      dictionary_digest: %s
      manifest_digest: %s
`, names.Publication, sourceName, names.Namespace, names.Snapshot, names.Sidecar, digests["sidecar_digest"],
			digests["dictionary_digest"], digests["manifest_digest"])
	}
	product := func(names finalv5mart.Names, spec finalv5mart.Spec, grain finalv5mart.Grain, description string) string {
		granularity := ""
		if grain == finalv5mart.GrainBlock {
			granularity = "      entity_key_granularity: block\n"
		}
		return fmt.Sprintf(`    - name: %s
      source: %s
      reporting_view: %s
      description: %s
      sensitivity: low
      fields:
%s      scopes:
        - %s
      allowed_operators: ["=", "<>", "<", "<=", ">", ">="]
      allowed_aggregates: [count, sum, min, max]
      snapshot: %s
      snapshot_publication: %s
      entity_key: [%s]
%s      fact_namespace: %s
      stable_relation_role: %s
`, names.Product, sourceName, spec.FrozenRelation, description, fields(spec), scopeColumn, names.Snapshot, names.Publication,
			strings.Join(spec.Key(grain), ", "), granularity, names.Namespace, names.Product)
	}
	metrics, status := r.metricsNames(), r.statusNames()
	return fmt.Sprintf(`# Generated by evaluation/cmd/final-v5-martload for arm %[1]s (%[2]s); not a profile Catalog.
catalog_version: final-v5-martload-%[1]s-%[2]s
sources:
    - name: %[3]s
      datasource_id: %[4]s
      type: postgres
      address: 127.0.0.1
      port: %[5]d
      database: %[6]s
      user: gateway_reader
      postgres_major_version: 16
      schema_digest: %[7]s
      secretRef: GATEWAY_DB_PASSWORD
snapshot_publications:
%[8]s%[9]sproducts:
%[10]s%[11]sscopes:
    - name: %[12]s
      type: enum
      description: synthetic owning department
      allowed_values: ["%[13]s"]
approval_routes:
    - sensitivity: low
      mode: manual
      approver: bob
      budget_profile: %[14]s
budget_profiles:
    - name: %[14]s
      max_queries: 100000
      max_rows: 100000000
      max_db_time: 24h0m0s
      query_timeout: 2h0m0s
      task_ttl: 12h0m0s
      max_release_facts: %[15]d
      max_influence_facts: %[16]d
      max_outcome_facts: %[17]d
      exposure_profile_version: taskgate-exposure-v5
      predicate_footprint:
        version: taskgate-predicate-footprint-v1
        max_raw_literals_per_query: 1000
        max_unique_atoms_per_query: 64
        max_atom_payload_bytes: 4096
        max_total_atom_payload_bytes: 262144
`, r.armID, label, sourceName, datasourceID, r.stack.Ports.Business, database, schemaDigest,
		publication(metrics), publication(status),
		product(metrics, r.metrics, r.grain, "Synthetic reporting mart (mart-v1 extended for E5)"),
		product(status, r.status, finalv5mart.GrainRow, "Synthetic monthly load status of the reporting mart"),
		scopeColumn, scopeValue, budgetName, limits.Release, limits.Dependency, limits.Outcome)
}

func (r *runner) cleanup() {
	r.gateway.Stop()
	r.oa.Stop()
	if r.pool != nil {
		r.pool.Close()
	}
	suffix := "-" + r.armID
	martstack.RemoveCgroups(cgroupRoot, "compile"+suffix, "install"+suffix, "gateway"+suffix, "oa"+suffix)
	if r.opts.keep {
		return
	}
	r.stack.RemoveContainers(context.Background())
	_ = os.RemoveAll(r.opts.workDir)
}

func fileSHA256(path string) string {
	printed := output("sha256sum", path)
	if fields := strings.Fields(printed); len(fields) > 0 {
		return fields[0]
	}
	return ""
}

func hostFacts() map[string]string {
	facts := map[string]string{"go": runtime.Version(), "cpus": strconv.Itoa(runtime.NumCPU())}
	if raw, err := os.ReadFile("/proc/meminfo"); err == nil {
		facts["meminfo_total"] = strings.TrimSpace(strings.SplitN(string(raw), "\n", 2)[0])
	}
	if raw, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
		facts["kernel"] = strings.TrimSpace(string(raw))
	}
	return facts
}

func output(name string, args ...string) string {
	printed, _ := exec.Command(name, args...).Output()
	return string(printed)
}

func round(value float64) int64 { return int64(math.Floor(value)) }
