package experiment

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func throughputTestHash(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}

// throughputRoundFixture builds a valid round: disjoint rows each charge
// 1/3/1 facts, identical rows settle one novel request per root and replay
// the rest; the retry mode resubmits the first contender of each root once.
func throughputRoundFixture(scale, mode string) Sample {
	cell, err := ParseThroughputCell(ThroughputWorkloadID, scale, mode)
	if err != nil {
		panic(err)
	}
	evidence := &ThroughputVerificationEvidence{Version: ThroughputEvidenceVersion, Roots: cell.Roots, Width: cell.Width,
		Overlap: cell.Overlap, ClientRetries: cell.ClientRetries, Product: "final_v5_result_heavy",
		BudgetProfile: "final-v5-benign-x4-v1", RowBase: 100, DrainMS: 500}
	for root := 1; root <= cell.Roots; root++ {
		evidence.RootTaskIDHashes = append(evidence.RootTaskIDHashes, throughputTestHash(fmt.Sprintf("root-%d", root)))
		ledger := ThroughputRootLedger{Root: root}
		for contender := 1; contender <= cell.Width; contender++ {
			request := ThroughputRequestEvidence{Root: root, Contender: contender,
				RequestIDHash:    throughputTestHash(fmt.Sprintf("request-%d-%d", root, contender)),
				LogicalSQLSHA256: throughputTestHash(fmt.Sprintf("sql-%d", contender)),
				StartedOffsetMS:  0.1, ClientMS: 100, EndToEndMS: 100, Attempts: 1, Outcome: "settled", RowCount: 1,
				CASAttempts: 1}
			if cell.ClientRetries > 0 && contender == 1 {
				request.Attempts, request.ConflictAttemptMS, request.EndToEndMS = 2, []float64{40}, 250
			}
			if cell.Overlap == "disjoint" || contender == 1 {
				request.ChargedRelease, request.ChargedDep, request.ChargedOutcome = 1, 3, 1
				ledger.After.Epoch++
				request.RootEpoch = ledger.After.Epoch
				ledger.After.ReleaseCardinality++
				ledger.After.DependencyCardinality += 3
				ledger.After.OutcomeCardinality++
			} else {
				request.SemanticReplay = true
			}
			evidence.Requests = append(evidence.Requests, request)
		}
		evidence.Ledgers = append(evidence.Ledgers, ledger)
	}
	evidence.Summary = SummarizeThroughputRound(*evidence)
	return Sample{ExperimentID: "throughput", Status: "pass", System: "taskgate", WorkloadID: ThroughputWorkloadID,
		Scale: scale, Mode: mode, RootTaskIDHash: evidence.RootTaskIDHashes[0], ClientFullDrainMS: evidence.DrainMS,
		ThroughputVerification: evidence}
}

func TestThroughputCellsParseExactlyTheFrozenMatrix(t *testing.T) {
	for _, scale := range []string{"k1-n10", "k1-n20", "k1-n30", "k1-n50", "k4-n10", "k4-n20", "k4-n30", "k4-n50"} {
		for _, mode := range []string{"disjoint", "identical", "disjoint_retry3"} {
			cell, err := ParseThroughputCell(ThroughputWorkloadID, scale, mode)
			if err != nil || cell.Roots < 1 || cell.Width < 10 || (mode == "disjoint_retry3") != (cell.ClientRetries == 3) {
				t.Fatalf("%s/%s: %+v %v", scale, mode, cell, err)
			}
		}
	}
	for _, bad := range [][3]string{{"other", "k1-n10", "disjoint"}, {ThroughputWorkloadID, "k0-n10", "disjoint"},
		{ThroughputWorkloadID, "k1-n10", "nested"}, {ThroughputWorkloadID, "k1-n10", "identical_retry3"},
		{ThroughputWorkloadID, "roots1-width10", "disjoint"}} {
		if _, err := ParseThroughputCell(bad[0], bad[1], bad[2]); err == nil {
			t.Fatalf("unfrozen cell %v was accepted", bad)
		}
	}
}

func TestThroughputRoundInvariants(t *testing.T) {
	for _, mode := range []string{"disjoint", "identical", "disjoint_retry3"} {
		for _, scale := range []string{"k1-n10", "k4-n20"} {
			if err := ValidateThroughputEvidence(throughputRoundFixture(scale, mode)); err != nil {
				t.Fatalf("valid %s/%s round refused: %v", scale, mode, err)
			}
		}
	}
	mutations := []struct {
		name, mode string
		mutate     func(*Sample)
	}{
		{"missing request", "disjoint", func(s *Sample) { e := s.ThroughputVerification; e.Requests = e.Requests[1:] }},
		{"repeated contender", "disjoint", func(s *Sample) { s.ThroughputVerification.Requests[1].Contender = 1 }},
		{"budget refusal", "disjoint", func(s *Sample) {
			r := &s.ThroughputVerification.Requests[0]
			r.Outcome, r.Code = "refused", "EXPOSURE_BUDGET_EXHAUSTED"
		}},
		{"harness error", "disjoint", func(s *Sample) { s.ThroughputVerification.Requests[0].Outcome = "error" }},
		{"charged conflict", "disjoint", func(s *Sample) {
			r := &s.ThroughputVerification.Requests[0]
			r.Outcome, r.Code, r.RowCount = "conflict", ThroughputConflictCode, 0
		}},
		{"resubmission without retry mode", "disjoint", func(s *Sample) {
			r := &s.ThroughputVerification.Requests[0]
			r.Attempts, r.ConflictAttemptMS = 2, []float64{10}
		}},
		{"zero-novelty disjoint row", "disjoint", func(s *Sample) {
			r := &s.ThroughputVerification.Requests[0]
			r.ChargedRelease, r.ChargedDep, r.ChargedOutcome = 0, 0, 0
		}},
		{"uneven disjoint charge", "disjoint", func(s *Sample) { s.ThroughputVerification.Requests[0].ChargedDep = 4 }},
		{"ledger not conserved", "disjoint", func(s *Sample) { s.ThroughputVerification.Ledgers[0].After.DependencyCardinality++ }},
		{"stale root", "disjoint", func(s *Sample) {
			l := &s.ThroughputVerification.Ledgers[0]
			l.Before.ReleaseCardinality, l.After.ReleaseCardinality = 1, l.After.ReleaseCardinality+1
		}},
		{"unexplained epoch", "disjoint", func(s *Sample) { s.ThroughputVerification.Ledgers[0].After.Epoch++ }},
		{"repeated epoch", "disjoint", func(s *Sample) { s.ThroughputVerification.Requests[1].RootEpoch = 1 }},
		{"two novel identical", "identical", func(s *Sample) {
			r := &s.ThroughputVerification.Requests[1]
			r.ChargedRelease, r.RootEpoch = 1, 2
			l := &s.ThroughputVerification.Ledgers[0]
			l.After.ReleaseCardinality++
			l.After.Epoch++
		}},
		{"request outside drain", "disjoint", func(s *Sample) { s.ThroughputVerification.Requests[0].StartedOffsetMS = 450 }},
		{"summary drift", "disjoint", func(s *Sample) { s.ThroughputVerification.Summary.Conflicts = 1 }},
		{"root identity", "disjoint", func(s *Sample) { s.RootTaskIDHash = throughputTestHash("other") }},
		{"cell binding", "disjoint", func(s *Sample) { s.ThroughputVerification.Width = 20 }},
		{"absent evidence", "disjoint", func(s *Sample) { s.ThroughputVerification = nil }},
	}
	for _, test := range mutations {
		t.Run(test.name, func(t *testing.T) {
			sample := throughputRoundFixture("k1-n10", test.mode)
			test.mutate(&sample)
			if test.name != "summary drift" && sample.ThroughputVerification != nil &&
				test.name != "root identity" {
				sample.ThroughputVerification.Summary = SummarizeThroughputRound(*sample.ThroughputVerification)
			}
			if err := ValidateThroughputEvidence(sample); err == nil {
				t.Fatal("mutated round was accepted")
			}
		})
	}
}

func TestThroughputQuantileIsType7(t *testing.T) {
	values := []float64{40, 10, 30, 20}
	if got := ThroughputQuantile(values, 0.5); got != 25 {
		t.Fatalf("p50 = %v", got)
	}
	if got := ThroughputQuantile(values, 0.95); got < 38.49 || got > 38.51 {
		t.Fatalf("p95 = %v", got)
	}
}

// The validator's invariants must hold on the retained P10 pilot rounds that
// started on a fresh root (first round of every cell): P10.B6
// p10-b6-throughput-02 without resubmission and P10-R2.C4b
// p10-r2-c4b-throughput-retry-01 with three. Nested footprints are not in
// v1.14 and are skipped.
func TestThroughputInvariantsHoldOnRetainedPilotRounds(t *testing.T) {
	type pilotRound struct {
		Cell          string                 `json:"cell"`
		Roots         int                    `json:"roots"`
		Width         int                    `json:"width"`
		Overlap       string                 `json:"overlap"`
		Round         int                    `json:"round"`
		ClientRetries int                    `json:"client_retries"`
		DrainMS       float64                `json:"drain_ms"`
		RootTaskHash  []string               `json:"root_task_id_hash"`
		Requests      []json.RawMessage      `json:"requests"`
		Ledgers       []ThroughputRootLedger `json:"ledgers"`
		Error         string                 `json:"error"`
	}
	root := filepath.Join("..", "..", "final-v5-wsl2", "raw")
	paths, _ := filepath.Glob(filepath.Join(root, "p10-b6-throughput-02", "deployments", "benign-x4", "*", "raw", "throughput.jsonl"))
	retry, _ := filepath.Glob(filepath.Join(root, "p10-r2-c4b-throughput-retry-01", "deployments", "benign-x4", "*", "raw", "throughput*.jsonl"))
	paths = append(paths, retry...)
	if len(paths) == 0 {
		t.Skip("retained P10 throughput pilot rounds are not in this checkout")
	}
	checked, conflicts := 0, 0
	for _, path := range paths {
		file, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		scanner := bufio.NewScanner(file)
		scanner.Buffer(make([]byte, 1<<20), 64<<20)
		for scanner.Scan() {
			var round pilotRound
			if err := json.Unmarshal(scanner.Bytes(), &round); err != nil {
				t.Fatal(err)
			}
			if round.Round != 1 || round.Overlap == "nested" || round.Error != "" {
				continue
			}
			mode := round.Overlap
			if round.ClientRetries == 3 {
				if round.Overlap != "disjoint" {
					continue
				}
				mode = "disjoint_retry3"
			} else if round.ClientRetries != 0 {
				continue
			}
			scale := fmt.Sprintf("k%d-n%d", round.Roots, round.Width)
			evidence := &ThroughputVerificationEvidence{Version: ThroughputEvidenceVersion, Roots: round.Roots,
				Width: round.Width, Overlap: round.Overlap, ClientRetries: round.ClientRetries,
				Product: "final_v5_result_heavy", BudgetProfile: "pilot", RootTaskIDHashes: round.RootTaskHash,
				DrainMS: round.DrainMS, Ledgers: round.Ledgers}
			for _, raw := range round.Requests {
				var request ThroughputRequestEvidence
				if err := json.Unmarshal(raw, &request); err != nil {
					t.Fatal(err)
				}
				if request.Attempts == 0 { // B6 predates the resubmission fields
					request.Attempts, request.EndToEndMS = 1, request.ClientMS
				}
				if request.Outcome == "refused" && request.Code == ThroughputConflictCode {
					request.Outcome = "conflict"
					conflicts++
				}
				evidence.Requests = append(evidence.Requests, request)
			}
			evidence.Summary = SummarizeThroughputRound(*evidence)
			sample := Sample{ExperimentID: "throughput", Status: "pass", System: "taskgate",
				WorkloadID: ThroughputWorkloadID, Scale: scale, Mode: mode, ClientFullDrainMS: round.DrainMS,
				RootTaskIDHash: round.RootTaskHash[0], ThroughputVerification: evidence}
			if err := ValidateThroughputEvidence(sample); err != nil {
				t.Fatalf("%s %s round 1: %v", filepath.Base(filepath.Dir(filepath.Dir(path))), round.Cell, err)
			}
			checked++
		}
		file.Close()
	}
	if checked == 0 || !strings.Contains(strings.Join(paths, " "), "retry") {
		t.Fatalf("checked %d retained rounds", checked)
	}
	t.Logf("validated %d retained pilot rounds (%d CONFLICT requests)", checked, conflicts)
}

func TestThroughputTerminalShapeAndConfigs(t *testing.T) {
	if !profileCampaignExperiment("throughput") {
		t.Fatal("the profile-campaign gate does not know throughput")
	}
	sample := throughputRoundFixture("k1-n10", "disjoint")
	if err := validateProfileCampaignTerminalShape(sample); err != nil {
		t.Fatalf("valid throughput round refused by the terminal shape: %v", err)
	}
	sample.ThroughputVerification.Ledgers[0].After.OutcomeCardinality++
	if err := validateProfileCampaignTerminalShape(sample); err == nil {
		t.Fatal("terminal shape accepted a non-conserving round")
	}
	sample.ThroughputVerification = nil
	if err := validateProfileCampaignTerminalShape(sample); err == nil {
		t.Fatal("terminal shape accepted a round without evidence")
	}
	prior := protocolRootOverride
	protocolRootOverride = filepath.Join("..", "..", "final-v5-wsl2", "protocol")
	t.Cleanup(func() { protocolRootOverride = prior })
	for _, name := range []string{"throughput.publication.json", "throughput.example.json"} {
		config, _, err := LoadConfig(filepath.Join("..", "..", "final-v5-wsl2", "config", name), "throughput")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		cells := 0
		for _, workload := range config.Workloads {
			cells += len(workload.Scales) * len(workload.Modes)
		}
		if cells != 24 {
			t.Fatalf("%s carries %d cells, want 24", name, cells)
		}
	}
}

// The settled-recovering CONFLICT is not a refusal: the request is retried
// under its own request_id and ends as an idempotent replay of the settled
// result (pilot-throughput-02).
func TestThroughputRecoveredRequestsAreSettlementsNotConflicts(t *testing.T) {
	sample := throughputRoundFixture("k1-n10", "disjoint")
	request := &sample.ThroughputVerification.Requests[2]
	request.RecoveryRetries, request.IdempotentReplay = 3, true
	sample.ThroughputVerification.Summary = SummarizeThroughputRound(*sample.ThroughputVerification)
	if err := ValidateThroughputEvidence(sample); err != nil {
		t.Fatalf("recovered settlement refused: %v", err)
	}
	if sample.ThroughputVerification.Summary.Recovered != 1 {
		t.Fatalf("recovered = %d", sample.ThroughputVerification.Summary.Recovered)
	}
	for name, mutate := range map[string]func(*ThroughputRequestEvidence){
		"idempotent without recovery": func(r *ThroughputRequestEvidence) { r.RecoveryRetries = 0 },
		"recovery without idempotent": func(r *ThroughputRequestEvidence) { r.IdempotentReplay = false },
		"unbounded recovery":          func(r *ThroughputRequestEvidence) { r.RecoveryRetries = ThroughputMaxRecoveryRetries + 1 },
		"recovering message counted as conflict": func(r *ThroughputRequestEvidence) {
			r.Outcome, r.Code, r.Message, r.RowCount = "conflict", ThroughputConflictCode, ThroughputSettledRecoveringMessage, 0
			r.ChargedRelease, r.ChargedDep, r.ChargedOutcome, r.RecoveryRetries, r.IdempotentReplay = 0, 0, 0, 0, false
		},
	} {
		t.Run(name, func(t *testing.T) {
			mutated := throughputRoundFixture("k1-n10", "disjoint")
			r := &mutated.ThroughputVerification.Requests[2]
			r.RecoveryRetries, r.IdempotentReplay = 3, true
			mutate(r)
			mutated.ThroughputVerification.Summary = SummarizeThroughputRound(*mutated.ThroughputVerification)
			if err := ValidateThroughputEvidence(mutated); err == nil {
				t.Fatal("mutated recovered request was accepted")
			}
		})
	}
}
