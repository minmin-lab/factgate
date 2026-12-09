// Command final-v5-grain measures declared accounting grain (E1): row grain
// versus block grain on the synthetic reporting mart (mart-v1), one arm
// (months, grain, width) per invocation, in a disposable environment of its
// own. Not a profile and not part of the sealed protocol: it runs at pilot
// class only and is not registered anywhere.
//
//	final-v5-grain -months 4 -grain block -width narrow -bin DIR -out DIR
//	final-v5-grain -table DIR      # human-readable table of every record in DIR
//
// Per arm it: starts its own control and business PostgreSQL and object store
// (containers wpmart-grain-*), loads mart-v1 (sql/datasets/mart-v1-generate.sql)
// and fingerprints it (mart-v1-probe.sql), publishes it through
// evaluation/internal/finalv5mart (both fail-closed checks), compiles the
// publication with snapshot-index (timed, peak RSS, bundle bytes), installs the
// sidecar, starts oa-demo and a Gateway on that one publication (RSS and the
// activation diagnostic's resident HOT bytes after load), obtains an approved
// task through request_data_task and the OA, runs the fixed workload, and
// checks every charged Dependency count against an independent SQL count.
// Each binary runs in its own memory-limited cgroup v2 leaf. A failure (cap,
// OOM, timeout) ends the arm as a recorded outcome, never as a crash.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"taskbound.local/agent-data-gateway/evaluation/internal/finalv5mart"
	"taskbound.local/agent-data-gateway/evaluation/internal/martstack"
	"taskbound.local/agent-data-gateway/internal/snapshotbundle"
)

// Everything this tool creates is named wpmart-*: containers, the cgroup
// subtree, and the run directory. Nothing else is touched.
const (
	containerPrefix = "wpmart-grain-"
	cgroupRoot      = "/sys/fs/cgroup/wpmart-grain"
	portControl     = 25481
	portBusiness    = 25482
	portObject      = 25483
	portOA          = 25484
	portGateway     = 25485
	sourceName      = "mart_src"
	datasourceID    = "taskgate-final-v5-mart"
	database        = "mart"
	budgetName      = "final-v5-grain-v1"
	gib             = int64(1 << 30)
)

type options struct {
	months                    int
	grain, width              string
	liftCaps                  bool
	binDir, outDir, workDir   string
	repo                      string
	timeout                   time.Duration
	gatewayMemory, compileMem int64
	warmups, samples          int
	replayBudget              time.Duration
	keep                      bool
	class                     string
}

func main() {
	var opts options
	var table string
	flag.IntVar(&opts.months, "months", 1, "monthly partitions (1..23)")
	flag.StringVar(&opts.grain, "grain", "block", "row or block")
	flag.StringVar(&opts.width, "width", "narrow", "narrow (9 columns) or wide (36 columns)")
	flag.BoolVar(&opts.liftCaps, "lift-caps", false, "experiment-only: lift the size caps (TASKGATE_EXPERIMENT_LIFT_SIZE_CAPS=grain, class pilot)")
	flag.StringVar(&opts.binDir, "bin", "", "directory with gateway, oa-demo, snapshot-index, snapshot-sidecar-install binaries")
	flag.StringVar(&opts.outDir, "out", "", "directory for the JSON record and logs")
	flag.StringVar(&opts.workDir, "work", "", "scratch directory for bundles (default <out>/work-<arm>)")
	flag.StringVar(&opts.repo, "repo", ".", "repository root")
	flag.DurationVar(&opts.timeout, "timeout", 2*time.Hour, "arm timeout")
	flag.Int64Var(&opts.gatewayMemory, "gateway-memory", 64*gib, "Gateway cgroup memory.max")
	flag.Int64Var(&opts.compileMem, "compiler-memory", 80*gib, "snapshot-index / installer cgroup memory.max")
	flag.IntVar(&opts.warmups, "warmups", 5, "replay warmups per query")
	flag.IntVar(&opts.samples, "samples", 30, "replay samples per query")
	flag.DurationVar(&opts.replayBudget, "replay-budget", 10*time.Minute, "wall-time budget for one query's replays")
	flag.BoolVar(&opts.keep, "keep", false, "keep containers and bundle after the arm (debugging)")
	flag.StringVar(&opts.class, "class", "pilot", "experiment class of every process: pilot, or publication (the sealed grain segment; the cap switch is then allowed only because grain is on the publication allow-list)")
	flag.StringVar(&table, "table", "", "print the table of every *.json record in this directory and exit")
	flag.Parse()
	if table != "" {
		if err := printTable(table); err != nil {
			fmt.Fprintln(os.Stderr, "final-v5-grain:", err)
			os.Exit(1)
		}
		return
	}
	if (opts.grain != "row" && opts.grain != "block") || (opts.width != "narrow" && opts.width != "wide") ||
		opts.months < 1 || opts.months > 23 || opts.binDir == "" || opts.outDir == "" ||
		(opts.class != "pilot" && opts.class != "publication") {
		flag.Usage()
		os.Exit(2)
	}
	arm := finalv5mart.Arm{Months: opts.months, Grain: finalv5mart.Grain(opts.grain), Wide: opts.width == "wide"}
	if opts.workDir == "" {
		opts.workDir = filepath.Join(opts.outDir, "work-"+arm.ID())
	}
	rec := runArm(opts, arm)
	encoded, _ := json.MarshalIndent(rec, "", "  ")
	path := filepath.Join(opts.outDir, arm.ID()+capsSuffix(opts)+".json")
	if err := os.WriteFile(path, append(encoded, '\n'), 0o640); err != nil {
		fmt.Fprintln(os.Stderr, "final-v5-grain: write record:", err)
		os.Exit(1)
	}
	fmt.Printf("record=%s status=%s phase=%s\n", path, rec.Outcome.Status, rec.Outcome.Phase)
}

func capsSuffix(opts options) string {
	if opts.liftCaps {
		return "-lifted"
	}
	return ""
}

// arm is the state of one run.
type armRun struct {
	opts     options
	arm      finalv5mart.Arm
	rec      *record
	spec     finalv5mart.Spec
	secrets  map[string]string
	stack    *martstack.Stack
	pool     *pgxpool.Pool
	gateway  *martstack.Process
	oa       *martstack.Process
	logs     string
	started  time.Time
	failPeak int64
}

func runArm(opts options, arm finalv5mart.Arm) *record {
	rec := &record{Schema: recordSchema, Experiment: "grain", Class: opts.class, ArmID: arm.ID() + capsSuffix(opts),
		Months: arm.Months, Grain: string(arm.Grain), Width: arm.Width(), StartedAt: time.Now().UTC(),
		ArmTimeout: opts.timeout.String(), CapsLifted: opts.liftCaps, Phases: map[string]*phaseRecord{},
		Host: hostFacts(), Dataset: map[string]string{}}
	rec.GitCommit = strings.TrimSpace(mustOutput("git", "-C", opts.repo, "rev-parse", "HEAD"))
	if opts.liftCaps {
		rec.CapLiftNote = "TASKGATE_EXPERIMENT_LIFT_SIZE_CAPS=grain with TASKGATE_EXPERIMENT_CLASS=" + opts.class +
			" for snapshot-index, snapshot-sidecar-install and the Gateway"
	}
	runner := &armRun{opts: opts, arm: arm, rec: rec, spec: finalv5mart.DefaultSpec(arm.Wide), started: time.Now(),
		logs: filepath.Join(opts.outDir, "logs-"+arm.ID()+capsSuffix(opts))}
	rec.Columns = len(runner.spec.Fields)
	runner.secrets = martstack.NewSecrets()
	runner.stack = &martstack.Stack{Prefix: containerPrefix, CgroupRoot: cgroupRoot,
		Ports: martstack.Ports{Control: portControl, Business: portBusiness, Object: portObject, OA: portOA, Gateway: portGateway},
		Repo:  opts.repo, Database: database, DatasourceID: datasourceID, Secrets: runner.secrets,
		BusinessInitSQL: filepath.Join(opts.repo, "evaluation/cmd/final-v5-grain/business-init.sql")}
	// SIGINT/SIGTERM end the arm like a timeout: recorded, then cleaned up.
	signalled, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(signalled, opts.timeout)
	defer cancel()
	phase, err := runner.execute(ctx)
	rec.Outcome.ElapsedSeconds = time.Since(runner.started).Seconds()
	if err != nil {
		if ctx.Err() != nil {
			err = fmt.Errorf("arm timeout %s reached: %w", opts.timeout, err)
		}
		rec.Outcome.Status, rec.Outcome.Phase, rec.Outcome.Error = "fail", phase, martstack.Tail(err.Error(), 4000)
		rec.Outcome.PeakMemory = runner.failPeak
	} else {
		rec.Outcome.Status = "pass"
		for _, query := range rec.Queries {
			if !query.DependencyMatches || query.Error != "" ||
				(query.Replay != nil && query.Replay.ChargedTotal != (facts{})) {
				rec.Outcome.Status, rec.Outcome.Phase = "fail", "accounting_check"
				rec.Outcome.Error = "a charged count differs from the independent SQL count, or a replay was charged"
			}
		}
	}
	runner.cleanup()
	return rec
}

func (r *armRun) execute(ctx context.Context) (string, error) {
	if err := os.MkdirAll(r.logs, 0o750); err != nil {
		return "setup", err
	}
	if err := os.MkdirAll(r.opts.workDir, 0o750); err != nil {
		return "setup", err
	}
	steps := []struct {
		name string
		run  func(context.Context) error
	}{
		{"infrastructure", r.infrastructure},
		{"dataset", r.dataset},
		{"publish", r.publish},
		{"compile", r.compile},
		{"install", r.install},
		{"gateway_start", r.startGateway},
		{"task", r.task},
		{"workload", r.workload},
	}
	for _, step := range steps {
		started := time.Now()
		fmt.Printf("== %s %s\n", r.rec.ArmID, step.name)
		err := step.run(ctx)
		if r.rec.Phases[step.name] == nil {
			r.rec.Phases[step.name] = &phaseRecord{}
		}
		r.rec.Phases[step.name].Seconds = time.Since(started).Seconds()
		if err != nil {
			return step.name, err
		}
	}
	return "", nil
}

func (r *armRun) infrastructure(ctx context.Context) error { return r.stack.Infrastructure(ctx) }

func (r *armRun) superDSN() string  { return r.stack.SuperDSN() }
func (r *armRun) readerDSN() string { return r.stack.ReaderDSN() }

func (r *armRun) dataset(ctx context.Context) error {
	datasets := filepath.Join(r.opts.repo, "evaluation/final-v5-wsl2/sql/datasets")
	wide := "off"
	if r.arm.Wide {
		wide = "on"
	}
	if _, err := martstack.PSQL(ctx, portBusiness, r.secrets["postgres"], database, "-v", "months="+strconv.Itoa(r.arm.Months),
		"-v", "wide="+wide, "-f", filepath.Join(datasets, "mart-v1-generate.sql")); err != nil {
		return err
	}
	output, err := martstack.PSQL(ctx, portBusiness, r.secrets["postgres"], database, "-At", "-F", "|",
		"-f", filepath.Join(datasets, "mart-v1-probe.sql"))
	if err != nil {
		return err
	}
	values := strings.Split(strings.TrimSpace(output), "|")
	names := []string{"months", "rows", "blocks", "columns", "sum_measure_1", "row_checksum", "status_rows", "status_row_sum", "fingerprint"}
	if len(values) != len(names) {
		return fmt.Errorf("probe printed %q", output)
	}
	for index, name := range names {
		r.rec.Dataset[name] = values[index]
	}
	r.rec.Dataset["generator"] = "evaluation/final-v5-wsl2/sql/datasets/mart-v1-generate.sql"
	r.rec.Dataset["generator_sha256"] = fileSHA256(filepath.Join(datasets, "mart-v1-generate.sql"))
	r.rec.Dataset["probe_sha256"] = fileSHA256(filepath.Join(datasets, "mart-v1-probe.sql"))
	r.rec.SourceRows, _ = strconv.ParseInt(values[1], 10, 64)
	r.rec.SourceBlocks, _ = strconv.ParseInt(values[2], 10, 64)
	return nil
}

func fileSHA256(path string) string {
	output, err := exec.Command("sha256sum", path).Output()
	if err != nil {
		return ""
	}
	return strings.Fields(string(output))[0]
}

func (r *armRun) publish(ctx context.Context) error {
	pool, err := pgxpool.New(ctx, r.superDSN())
	if err != nil {
		return err
	}
	r.pool = pool
	if err := finalv5mart.Publish(ctx, finalv5mart.Postgres{Pool: pool}, r.spec, r.arm.Grain); err != nil {
		return err
	}
	return pool.QueryRow(ctx, "SELECT count(*) FROM "+r.spec.PublicationSource(r.arm.Grain)).Scan(&r.rec.PublishedRows)
}

func (r *armRun) capEnv() []string {
	if !r.opts.liftCaps {
		return nil
	}
	return []string{snapshotbundle.ExperimentCapLiftEnv + "=grain", snapshotbundle.ExperimentClassEnv + "=" + r.opts.class}
}

func (r *armRun) bundleDir() string { return filepath.Join(r.opts.workDir, "bundles") }
func (r *armRun) inputPath() string { return filepath.Join(r.opts.workDir, "input.json") }

func (r *armRun) compile(ctx context.Context) error {
	digest, err := r.schemaDigest(ctx)
	if err != nil {
		return fmt.Errorf("schema digest: %w", err)
	}
	r.rec.Dataset["schema_digest"] = digest
	input, err := finalv5mart.SnapshotInput(r.spec, r.arm, sourceName, datasourceID, digest)
	if err != nil {
		return err
	}
	encoded, _ := json.MarshalIndent(input, "", "  ")
	if err := os.WriteFile(r.inputPath(), encoded, 0o640); err != nil {
		return err
	}
	_ = os.RemoveAll(r.bundleDir())
	if err := os.MkdirAll(r.bundleDir(), 0o750); err != nil {
		return err
	}
	logPath := filepath.Join(r.logs, "snapshot-index.log")
	phase := &phaseRecord{CgroupMemoryMax: r.opts.compileMem}
	r.rec.Phases["compile"] = phase
	err = r.measured(ctx, "compile", phase, r.opts.compileMem, append([]string{"SNAPSHOT_POSTGRES_DSN=" + r.readerDSN()}, r.capEnv()...),
		logPath, filepath.Join(r.opts.binDir, "snapshot-index"), "-input", r.inputPath(), "-output-dir", r.bundleDir())
	r.rec.Bundle.Bytes, r.rec.Bundle.Files = martstack.DirBytes(r.bundleDir())
	for name, size := range r.rec.Bundle.Files {
		if strings.HasSuffix(name, ".hot.tgord") {
			r.rec.Bundle.HotBytes = size
		}
	}
	if err != nil {
		return fmt.Errorf("snapshot-index: %w: %s", err, martstack.LogTail(logPath))
	}
	printed, _ := os.ReadFile(logPath)
	digests := map[string]string{}
	for _, match := range regexp.MustCompile(`(?m)^(\w+_digest)=([0-9a-f]{64})$`).FindAllStringSubmatch(string(printed), -1) {
		digests[match[1]] = match[2]
	}
	if digests["manifest_digest"] == "" || digests["sidecar_digest"] == "" || digests["dictionary_digest"] == "" {
		return errors.New("snapshot-index did not print the publication digests")
	}
	r.rec.Bundle.ManifestDigest = digests["manifest_digest"]
	return os.WriteFile(r.catalogPath(), []byte(r.catalogYAML(digest, digests)), 0o640)
}

// measured runs one offline binary to completion in its own cgroup.
func (r *armRun) measured(ctx context.Context, name string, phase *phaseRecord, memoryMax int64, env []string,
	logPath, binary string, args ...string) error {
	group, err := martstack.NewCgroup(cgroupRoot, name, memoryMax)
	if err != nil {
		return err
	}
	defer group.Remove()
	// GNU time reports the child's peak RSS (ru_maxrss) even when the child
	// lives for less than one /proc sampling interval.
	timeFile := logPath + ".maxrss"
	_ = os.Remove(timeFile)
	proc, err := martstack.StartProcess(ctx, group, env, logPath, "/usr/bin/time",
		append([]string{"-f", "%M", "-o", timeFile, binary}, args...)...)
	if err != nil {
		return err
	}
	waitErr := proc.Wait(ctx)
	_, _, peak := proc.Memory()
	var hwm int64
	if raw, readErr := os.ReadFile(timeFile); readErr == nil {
		lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
		if kib, parseErr := strconv.ParseInt(strings.TrimSpace(lines[len(lines)-1]), 10, 64); parseErr == nil {
			hwm = kib * 1024
		}
	}
	if hwm == 0 {
		// Killed before GNU time could report (arm timeout): the cgroup peak is
		// the remaining bound and includes page cache.
		hwm = peak
	}
	phase.PeakRSSBytes, phase.CgroupPeakBytes = hwm, peak
	phase.OOMKills = group.Events()["oom_kill"]
	if waitErr != nil {
		phase.ExitError = waitErr.Error()
		r.failPeak = hwm
		if phase.OOMKills > 0 {
			return fmt.Errorf("OOM-killed at cgroup memory.max=%d (%w)", memoryMax, waitErr)
		}
	}
	return waitErr
}

func (r *armRun) install(ctx context.Context) error {
	phase := &phaseRecord{CgroupMemoryMax: r.opts.compileMem}
	r.rec.Phases["install"] = phase
	logPath := filepath.Join(r.logs, "snapshot-sidecar-install.log")
	err := r.measured(ctx, "install", phase, r.opts.compileMem,
		append([]string{"SNAPSHOT_INSTALL_POSTGRES_DSN=" + r.superDSN()}, r.capEnv()...), logPath,
		filepath.Join(r.opts.binDir, "snapshot-sidecar-install"), "-artifact-dir", r.bundleDir(), "-input", r.inputPath())
	if err != nil {
		return fmt.Errorf("snapshot-sidecar-install: %w: %s", err, martstack.LogTail(logPath))
	}
	return nil
}

func (r *armRun) catalogPath() string { return filepath.Join(r.opts.workDir, "catalog.yaml") }

// schemaDigest computes the live reporting-view attestation the way
// evaluation/cmd/schema-digest does, from a Catalog carrying placeholder
// publication digests (the attestation does not read them).
func (r *armRun) schemaDigest(ctx context.Context) (string, error) {
	zero := strings.Repeat("0", 64)
	placeholder := strings.Repeat("1", 64)
	path := r.catalogPath() + ".schema"
	if err := os.WriteFile(path, []byte(r.catalogYAML(zero, map[string]string{"manifest_digest": placeholder,
		"sidecar_digest": strings.Repeat("2", 64), "dictionary_digest": strings.Repeat("3", 64)})), 0o640); err != nil {
		return "", err
	}
	return r.stack.SchemaDigest(ctx, path)
}

func (r *armRun) catalogYAML(schemaDigest string, digests map[string]string) string {
	var fields strings.Builder
	columns := make([]string, 0, len(r.spec.Fields))
	for _, field := range r.spec.Fields {
		columns = append(columns, field.Name)
		fmt.Fprintf(&fields, "        - name: %s\n          type: %s\n          description: synthetic %s column\n",
			field.Name, field.Type, field.Name)
		if field.Type == "text" {
			fields.WriteString("          collation: en_US.utf8\n          collation_version: \"2.36\"\n")
		}
	}
	granularity := ""
	if r.arm.Grain == finalv5mart.GrainBlock {
		granularity = "      entity_key_granularity: block\n"
	}
	return fmt.Sprintf(`# Generated by evaluation/cmd/final-v5-grain for arm %[1]s; not a profile Catalog.
catalog_version: final-v5-grain-%[1]s
sources:
    - name: %[2]s
      datasource_id: %[3]s
      type: postgres
      address: 127.0.0.1
      port: %[4]d
      database: %[5]s
      user: gateway_reader
      postgres_major_version: 16
      schema_digest: %[6]s
      secretRef: GATEWAY_DB_PASSWORD
snapshot_publications:
    - name: %[7]s
      source: %[2]s
      source_namespace: %[8]s
      snapshot: %[9]s
      ordinal_sidecar: %[10]s
      sidecar_digest: %[11]s
      dictionary_digest: %[12]s
      manifest_digest: %[13]s
products:
    - name: %[14]s
      source: %[2]s
      reporting_view: %[15]s
      description: Synthetic reporting mart (mart-v1) for the declared-grain experiment
      sensitivity: low
      fields:
%[16]s      scopes:
        - %[17]s
      allowed_operators: ["=", "<", "<=", ">", ">="]
      allowed_aggregates: [count, sum]
      snapshot: %[9]s
      snapshot_publication: %[7]s
      entity_key: [%[18]s]
%[19]s      fact_namespace: %[8]s
      stable_relation_role: %[14]s
scopes:
    - name: %[17]s
      type: enum
      description: synthetic owning department
      allowed_values: ["%[20]s"]
approval_routes:
    - sensitivity: low
      mode: manual
      approver: bob
      budget_profile: %[21]s
budget_profiles:
    - name: %[21]s
      max_queries: 10000
      max_rows: 1000000
      max_db_time: 24h0m0s
      query_timeout: 2h0m0s
      task_ttl: 12h0m0s
      max_release_facts: 1000000000
      max_influence_facts: 1000000000000
      max_outcome_facts: 1000000
      exposure_profile_version: taskgate-exposure-v5
      predicate_footprint:
        version: taskgate-predicate-footprint-v1
        max_raw_literals_per_query: 1000
        max_unique_atoms_per_query: 64
        max_atom_payload_bytes: 4096
        max_total_atom_payload_bytes: 262144
`, r.arm.ID(), sourceName, datasourceID, portBusiness, database, schemaDigest, r.arm.PublicationName(),
		finalv5mart.FactNamespace, r.arm.Snapshot(), r.arm.Sidecar(), digests["sidecar_digest"], digests["dictionary_digest"],
		digests["manifest_digest"], finalv5mart.Product, finalv5mart.FrozenRelation, fields.String(), finalv5mart.ScopeColumn,
		strings.Join(r.spec.Key(r.arm.Grain), ", "), granularity, finalv5mart.ScopeValue, budgetName)
}

func (r *armRun) gatewayURL() string { return r.stack.GatewayURL() }

func (r *armRun) startGateway(ctx context.Context) error {
	var err error
	r.oa, err = r.stack.StartOA(ctx, r.opts.binDir, r.logs)
	if err != nil {
		return err
	}
	gatewayTemp := filepath.Join(r.opts.workDir, "gateway-tmp")
	if err := os.MkdirAll(gatewayTemp, 0o700); err != nil {
		return err
	}
	group, err := martstack.NewCgroup(cgroupRoot, "gateway", r.opts.gatewayMemory)
	if err != nil {
		return err
	}
	// martstack sets TASKGATE_EXPERIMENT_CLASS=pilot; the arm's class comes
	// last and wins (os/exec keeps the last value of a duplicated key).
	env := r.stack.GatewayEnv(r.catalogPath(), r.bundleDir(), gatewayTemp,
		append(r.capEnv(), "TASKGATE_EXPERIMENT_CLASS="+r.opts.class)...)
	logPath := filepath.Join(r.logs, "gateway.log")
	started := time.Now()
	r.gateway, err = martstack.StartProcess(ctx, group, env, logPath, filepath.Join(r.opts.binDir, "gateway"))
	if err != nil {
		return err
	}
	phase := &phaseRecord{CgroupMemoryMax: r.opts.gatewayMemory}
	r.rec.Phases["gateway_start"] = phase
	if err := r.stack.WaitReady(ctx, r.gateway, logPath); err != nil {
		_, hwm, peak := r.gateway.Memory()
		phase.PeakRSSBytes, phase.CgroupPeakBytes, phase.OOMKills = hwm, peak, group.Events()["oom_kill"]
		r.failPeak = hwm
		return err
	}
	r.rec.Gateway.StartupSeconds = time.Since(started).Seconds()
	time.Sleep(2 * time.Second)
	rss, hwm, peak := r.gateway.Memory()
	r.rec.Gateway.RSSAfterLoadBytes, r.rec.Gateway.PeakRSSAfterLoadBytes, r.rec.Gateway.CgroupPeakAfterLoad = rss, hwm, peak
	phase.PeakRSSBytes, phase.CgroupPeakBytes = hwm, peak
	return r.diagnostic(ctx)
}

func (r *armRun) diagnostic(ctx context.Context) error {
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, r.gatewayURL()+"/admin/v1/evaluation/profile-activation", nil)
	request.Header.Set("Authorization", "Bearer "+r.secrets["admin_token"])
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return fmt.Errorf("activation diagnostic: %w", err)
	}
	defer response.Body.Close()
	var body map[string]any
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil || response.StatusCode != http.StatusOK {
		return fmt.Errorf("activation diagnostic: status %d: %v", response.StatusCode, err)
	}
	activation, _ := body["activation"].(map[string]any)
	if activation == nil {
		return errors.New("activation diagnostic has no activation")
	}
	delete(activation, "process_instance_nonce")
	r.rec.Gateway.Diagnostic = activation
	number := func(name string) int64 {
		value, _ := activation[name].(float64)
		return int64(value)
	}
	r.rec.Gateway.DictionaryHotBytes = number("actual_hot_bytes")
	r.rec.Gateway.ConfiguredHotLimitBytes = number("configured_hot_limit_bytes")
	lifted, _ := activation["experiment_size_caps_lifted"].(bool)
	if lifted != r.opts.liftCaps {
		return fmt.Errorf("activation diagnostic says size caps lifted=%v; the arm asked for %v", lifted, r.opts.liftCaps)
	}
	return nil
}

func (r *armRun) cleanup() {
	r.gateway.Stop()
	r.oa.Stop()
	if r.pool != nil {
		r.pool.Close()
	}
	martstack.RemoveCgroups(cgroupRoot, "compile", "install", "gateway", "oa")
	if r.opts.keep {
		return
	}
	r.stack.RemoveContainers(context.Background())
	_ = os.RemoveAll(r.opts.workDir)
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

func mustOutput(name string, args ...string) string {
	output, _ := exec.Command(name, args...).Output()
	return string(output)
}
