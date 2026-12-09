package experiment

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
)

// ThroughputEvidenceVersion names the throughput round wire contract
// (contract v1.14, protocol profile "throughput").
//
// One sample is one round of one cell. A cell is K independent root tasks with
// N delegated contenders each, provisioned fresh for the round through the
// real request/OA/grant path on the benign-x4 route (ample budget). All K*N
// contenders are released together by a start barrier and each issues one
// query_sql; the round drains when the last call returns. Per request the
// evidence keeps the client latency, the outcome and refusal code, the
// response's charges and the Outcome-radix CAS telemetry; per root it keeps
// the complete ledger snapshot before and after the round. Every number the
// paper reports (novel and settled queries per second, client p50/p95, CONFLICT
// counts) is recomputable from these records.
const ThroughputEvidenceVersion = "taskgate-final-v5-throughput-evidence-v1"

// ThroughputWorkloadID is the frozen workload of the throughput experiment.
const ThroughputWorkloadID = "ample-budget-throughput-v1"

// ThroughputConflictCode is the public code a request ends with when the
// Outcome-set CAS gives up on the root head (internal/control/result.go,
// ordinalCASMaxAttempts). It is the only refusal an ample-budget round may
// contain; any other refusal or harness error fails the sample.
const ThroughputConflictCode = "CONFLICT"

// ThroughputSettledRecoveringMessage is the CONFLICT the Gateway answers when
// the settlement has committed but the canonical Parquet is still being
// published (internal/gateway/result_artifact.go). It is not a refusal: the
// effect is in the root head, and the documented client action is to retry
// the SAME request_id until the completed result is returned. pilot-throughput-02
// (2026-12-01) saw it 28 times next to 44 Outcome-set CAS CONFLICTs; the first
// adapter counted it as an uncharged CONFLICT and resubmitted under a new
// request_id, which then settled with zero novelty.
const ThroughputSettledRecoveringMessage = "结果已结算，规范 Parquet 正在恢复；请使用相同 request_id 重试"

// ThroughputMaxRecoveryRetries bounds the same-request_id retries of one
// request; a request still recovering after them fails the sample.
const ThroughputMaxRecoveryRetries = 40

var throughputScalePattern = regexp.MustCompile(`^k([1-9][0-9]*)-n([1-9][0-9]*)$`)

// ThroughputCell is the parsed identity of one throughput cell.
type ThroughputCell struct {
	Roots, Width  int
	Overlap       string // disjoint | identical
	ClientRetries int    // resubmissions after CONFLICT (0, or 3 for disjoint_retry3)
}

// ParseThroughputCell maps scale kK-nN and mode {disjoint, identical,
// disjoint_retry3} to the cell identity, refusing anything else.
func ParseThroughputCell(workloadID, scale, mode string) (ThroughputCell, error) {
	if workloadID != ThroughputWorkloadID {
		return ThroughputCell{}, fmt.Errorf("throughput workload %q is not frozen", workloadID)
	}
	match := throughputScalePattern.FindStringSubmatch(scale)
	if match == nil {
		return ThroughputCell{}, fmt.Errorf("throughput scale %q is not kK-nN", scale)
	}
	roots, _ := strconv.Atoi(match[1])
	width, _ := strconv.Atoi(match[2])
	if roots > 16 || width > 100 {
		return ThroughputCell{}, fmt.Errorf("throughput scale %q exceeds the harness bounds", scale)
	}
	cell := ThroughputCell{Roots: roots, Width: width}
	switch mode {
	case "disjoint", "identical":
		cell.Overlap = mode
	case "disjoint_retry3":
		cell.Overlap, cell.ClientRetries = "disjoint", 3
	default:
		return ThroughputCell{}, fmt.Errorf("throughput mode %q is not frozen", mode)
	}
	return cell, nil
}

// ThroughputRequestEvidence is one contender's call in a round.
type ThroughputRequestEvidence struct {
	Root             int     `json:"root"`
	Contender        int     `json:"contender"`
	RequestIDHash    string  `json:"request_id_hash"`
	LogicalSQLSHA256 string  `json:"logical_sql_sha256"`
	StartedOffsetMS  float64 `json:"started_offset_ms"`
	// ClientMS is the final attempt's own latency; EndToEndMS runs from the
	// first attempt's start to the final return, resubmission backoff included.
	ClientMS          float64   `json:"client_ms"`
	EndToEndMS        float64   `json:"end_to_end_ms"`
	Attempts          int       `json:"attempts"`
	ConflictAttemptMS []float64 `json:"conflict_attempt_ms,omitempty"`
	// Outcome is "settled" or "conflict" (the final attempt returned CONFLICT).
	Outcome string `json:"outcome"`
	Code    string `json:"code,omitempty"`
	// Message is the Gateway's message for a non-settled final reply.
	Message string `json:"message,omitempty"`
	// RecoveryRetries counts same-request_id retries after the
	// settled-recovering CONFLICT (ThroughputSettledRecoveringMessage).
	RecoveryRetries  int   `json:"recovery_retries,omitempty"`
	RowCount         int64 `json:"row_count"`
	SemanticReplay   bool  `json:"semantic_replay"`
	IdempotentReplay bool  `json:"idempotent_replay"`
	ChargedRelease   int64 `json:"charged_release_facts"`
	ChargedDep       int64 `json:"charged_dependency_facts"`
	ChargedOutcome   int64 `json:"charged_outcome_facts"`
	CASAttempts      int64 `json:"cas_attempts"`
	CASConflicts     int64 `json:"cas_conflicts"`
	CASRetries       int64 `json:"cas_retries"`
	RootEpoch        int64 `json:"root_epoch"`
}

// Novel reports whether a settled request charged any fact.
func (request ThroughputRequestEvidence) Novel() bool {
	return request.Outcome == "settled" && request.ChargedRelease+request.ChargedDep+request.ChargedOutcome > 0
}

// ThroughputRootLedger is one root's complete ledger around the round.
type ThroughputRootLedger struct {
	Root   int                `json:"root"`
	Before RootLedgerSnapshot `json:"before"`
	After  RootLedgerSnapshot `json:"after"`
}

// ThroughputRoundSummary is recomputed by the validator from the requests.
type ThroughputRoundSummary struct {
	Requests          int     `json:"requests"`
	Settled           int     `json:"settled"`
	Novel             int     `json:"novel"`
	ZeroNovelty       int     `json:"zero_novelty"`
	Conflicts         int     `json:"conflicts"`
	Resubmissions     int     `json:"resubmissions"`
	SettledAfterRetry int     `json:"settled_after_retry"`
	Recovered         int     `json:"recovered"`
	SettledPerSecond  float64 `json:"settled_per_second"`
	NovelPerSecond    float64 `json:"novel_per_second"`
	CASAttempts       int64   `json:"cas_attempts"`
	CASConflicts      int64   `json:"cas_conflicts"`
	CASRetries        int64   `json:"cas_retries"`
}

// ThroughputVerificationEvidence is the retained round.
type ThroughputVerificationEvidence struct {
	Version       string `json:"version"`
	Roots         int    `json:"roots"`
	Width         int    `json:"width"`
	Overlap       string `json:"overlap"`
	ClientRetries int    `json:"client_retries"`
	Product       string `json:"product"`
	BudgetProfile string `json:"budget_profile"`
	// RowBase offsets this round's footprints (row_id) so no two rounds of a
	// deployment send the same statement.
	RowBase          int64                       `json:"row_base"`
	RootTaskIDHashes []string                    `json:"root_task_id_hashes"`
	DrainMS          float64                     `json:"drain_ms"`
	Requests         []ThroughputRequestEvidence `json:"requests"`
	Ledgers          []ThroughputRootLedger      `json:"ledgers"`
	Summary          ThroughputRoundSummary      `json:"summary"`
}

// SummarizeThroughputRound derives the round summary from its requests.
func SummarizeThroughputRound(evidence ThroughputVerificationEvidence) ThroughputRoundSummary {
	summary := ThroughputRoundSummary{Requests: len(evidence.Requests)}
	for _, request := range evidence.Requests {
		switch request.Outcome {
		case "settled":
			summary.Settled++
			if request.Novel() {
				summary.Novel++
			} else {
				summary.ZeroNovelty++
			}
			if request.Attempts > 1 {
				summary.SettledAfterRetry++
			}
			if request.RecoveryRetries > 0 {
				summary.Recovered++
			}
		case "conflict":
			summary.Conflicts++
		}
		if request.Attempts > 1 {
			summary.Resubmissions += request.Attempts - 1
		}
		summary.CASAttempts += request.CASAttempts
		summary.CASConflicts += request.CASConflicts
		summary.CASRetries += request.CASRetries
	}
	if evidence.DrainMS > 0 {
		summary.SettledPerSecond = float64(summary.Settled) / (evidence.DrainMS / 1000)
		summary.NovelPerSecond = float64(summary.Novel) / (evidence.DrainMS / 1000)
	}
	return summary
}

// ThroughputQuantile is the Hyndman-Fan type-7 quantile the paper uses
// everywhere; the paper pools the requests of a cell's measured rounds.
func ThroughputQuantile(values []float64, q float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	h := float64(len(sorted)-1) * q
	lo := int(h)
	if lo+1 >= len(sorted) {
		return sorted[len(sorted)-1]
	}
	return sorted[lo] + (h-float64(lo))*(sorted[lo+1]-sorted[lo])
}

// ValidateThroughputEvidence is the fail-closed gate for one throughput round.
// It asserts, for every round:
//   - the evidence is bound to the sample's cell (K, N, overlap, retries) and
//     carries exactly K*N requests, each (root, contender) once;
//   - every request either settled or ended CONFLICT; any other refusal or a
//     harness error is not a measurement and fails the sample;
//   - a CONFLICT charged nothing and returned no rows; a settled request
//     returned the one row it asked for; resubmissions happen only in the
//     retry mode, at most ClientRetries times, each after a CONFLICT;
//   - disjoint: every settled request is novel and all novel requests of the
//     round charge the same facts (one row each); identical: per root exactly
//     one settled request is novel and every other settled request charges
//     nothing;
//   - per root, the fresh root starts empty; its ledger moved by exactly the
//     summed charges of its settled requests (charge conservation); its head
//     epoch advanced once per novel settlement and the novel settlements
//     report distinct epochs inside that interval (the head is the sequence
//     of admitted effects, nothing else published);
//   - the drain covers every request and the stored summary equals the one
//     recomputed from the requests.
func ValidateThroughputEvidence(sample Sample) error {
	if sample.ExperimentID != "throughput" || sample.Status != "pass" || sample.System != "taskgate" {
		return errors.New("throughput evidence validation requires a passing TaskGate throughput sample")
	}
	cell, err := ParseThroughputCell(sample.WorkloadID, sample.Scale, sample.Mode)
	if err != nil {
		return err
	}
	evidence := sample.ThroughputVerification
	if evidence == nil || evidence.Version != ThroughputEvidenceVersion || evidence.Roots != cell.Roots ||
		evidence.Width != cell.Width || evidence.Overlap != cell.Overlap || evidence.ClientRetries != cell.ClientRetries ||
		evidence.Product == "" || evidence.BudgetProfile == "" || evidence.RowBase < 0 {
		return errors.New("throughput evidence is absent or not bound to its cell")
	}
	if len(evidence.RootTaskIDHashes) != cell.Roots || len(evidence.Ledgers) != cell.Roots {
		return errors.New("throughput evidence does not carry one root hash and one ledger per root")
	}
	seenRoots := map[string]bool{}
	for _, hash := range evidence.RootTaskIDHashes {
		if !validSHA256(hash) || seenRoots[hash] {
			return errors.New("throughput root hashes are invalid or repeated")
		}
		seenRoots[hash] = true
	}
	if sample.RootTaskIDHash != evidence.RootTaskIDHashes[0] {
		return errors.New("throughput sample root identity differs from its first root")
	}
	if len(evidence.Requests) != cell.Roots*cell.Width || !(evidence.DrainMS > 0) {
		return fmt.Errorf("throughput round carries %d requests, want %d, with a positive drain",
			len(evidence.Requests), cell.Roots*cell.Width)
	}
	type key struct{ root, contender int }
	seen := map[key]bool{}
	charges := map[int][3]int64{}
	novelEpochs := map[int][]int64{}
	novelPerRoot := map[int]int{}
	settledPerRoot := map[int]int{}
	var novelCharge *[3]int64
	for index, request := range evidence.Requests {
		id := key{request.Root, request.Contender}
		if request.Root < 1 || request.Root > cell.Roots || request.Contender < 1 || request.Contender > cell.Width || seen[id] {
			return fmt.Errorf("throughput request %d has an unknown or repeated (root, contender)", index+1)
		}
		seen[id] = true
		if !validSHA256(request.RequestIDHash) || !validSHA256(request.LogicalSQLSHA256) ||
			!(request.ClientMS > 0) || request.StartedOffsetMS < 0 || request.EndToEndMS < request.ClientMS ||
			request.StartedOffsetMS+request.EndToEndMS > evidence.DrainMS+1 {
			return fmt.Errorf("throughput request %d timing or identity is invalid", index+1)
		}
		if request.Attempts < 1 || request.Attempts > cell.ClientRetries+1 || len(request.ConflictAttemptMS) != request.Attempts-1 {
			return fmt.Errorf("throughput request %d made %d attempts under %d permitted resubmissions",
				index+1, request.Attempts, cell.ClientRetries)
		}
		for _, conflictMS := range request.ConflictAttemptMS {
			if !(conflictMS > 0) {
				return fmt.Errorf("throughput request %d retains a non-positive conflict attempt", index+1)
			}
		}
		if request.RecoveryRetries < 0 || request.RecoveryRetries > ThroughputMaxRecoveryRetries {
			return fmt.Errorf("throughput request %d made %d same-request recovery retries", index+1, request.RecoveryRetries)
		}
		if request.CASAttempts < 0 || request.CASConflicts < 0 || request.CASRetries < 0 {
			return fmt.Errorf("throughput request %d reports negative CAS telemetry", index+1)
		}
		switch request.Outcome {
		case "conflict":
			if request.Code != ThroughputConflictCode || request.Message == ThroughputSettledRecoveringMessage ||
				request.RecoveryRetries != 0 || request.RowCount != 0 ||
				request.ChargedRelease != 0 || request.ChargedDep != 0 || request.ChargedOutcome != 0 ||
				request.Attempts != cell.ClientRetries+1 {
				return fmt.Errorf("throughput request %d CONFLICT is not an uncharged final refusal", index+1)
			}
		case "settled":
			// An idempotent replay is the expected final reply of a request that
			// recovered under its own request_id, and nothing else.
			if request.Code != "" || request.RowCount != 1 || request.ChargedRelease < 0 || request.ChargedDep < 0 ||
				request.ChargedOutcome < 0 || request.IdempotentReplay != (request.RecoveryRetries > 0) {
				return fmt.Errorf("throughput request %d settlement shape is invalid", index+1)
			}
			settledPerRoot[request.Root]++
			total := charges[request.Root]
			total[0] += request.ChargedRelease
			total[1] += request.ChargedDep
			total[2] += request.ChargedOutcome
			charges[request.Root] = total
			if request.Novel() {
				novelPerRoot[request.Root]++
				novelEpochs[request.Root] = append(novelEpochs[request.Root], request.RootEpoch)
				charge := [3]int64{request.ChargedRelease, request.ChargedDep, request.ChargedOutcome}
				if cell.Overlap == "disjoint" {
					if novelCharge == nil {
						novelCharge = &charge
					} else if *novelCharge != charge {
						return fmt.Errorf("throughput request %d charged %v, the round's other disjoint rows %v", index+1, charge, *novelCharge)
					}
				}
			} else if cell.Overlap == "disjoint" {
				return fmt.Errorf("throughput request %d settled a disjoint row without novelty", index+1)
			}
		default:
			return fmt.Errorf("throughput request %d outcome %q is not a measurement (code %q)", index+1, request.Outcome, request.Code)
		}
	}
	for _, ledger := range evidence.Ledgers {
		root := ledger.Root
		if root < 1 || root > cell.Roots {
			return errors.New("throughput ledger names an unknown root")
		}
		before, after := ledger.Before, ledger.After
		if before.ReleaseCardinality != 0 || before.DependencyCardinality != 0 || before.OutcomeCardinality != 0 {
			return fmt.Errorf("throughput root %d was not fresh at the start of the round", root)
		}
		total := charges[root]
		if after.ReleaseCardinality-before.ReleaseCardinality != total[0] ||
			after.DependencyCardinality-before.DependencyCardinality != total[1] ||
			after.OutcomeCardinality-before.OutcomeCardinality != total[2] {
			return fmt.Errorf("throughput root %d ledger moved differently from the summed charges", root)
		}
		if after.Epoch-before.Epoch != int64(novelPerRoot[root]) {
			return fmt.Errorf("throughput root %d head advanced %d epochs for %d novel settlements",
				root, after.Epoch-before.Epoch, novelPerRoot[root])
		}
		epochs := map[int64]bool{}
		for _, epoch := range novelEpochs[root] {
			if epoch <= before.Epoch || epoch > after.Epoch || epochs[epoch] {
				return fmt.Errorf("throughput root %d novel settlements do not occupy distinct head epochs", root)
			}
			epochs[epoch] = true
		}
		if cell.Overlap == "identical" {
			want := 0
			if settledPerRoot[root] > 0 {
				want = 1
			}
			if novelPerRoot[root] != want {
				return fmt.Errorf("throughput root %d settled %d novel identical requests, want %d", root, novelPerRoot[root], want)
			}
		}
	}
	recomputed := SummarizeThroughputRound(*evidence)
	if !sameThroughputSummary(recomputed, evidence.Summary) {
		return errors.New("throughput summary differs from its requests")
	}
	if sample.ClientFullDrainMS != evidence.DrainMS {
		return errors.New("throughput sample drain differs from its round")
	}
	return nil
}

func sameThroughputSummary(left, right ThroughputRoundSummary) bool {
	close := func(a, b float64) bool { return math.Abs(a-b) <= 1e-9*math.Max(1, math.Abs(a)) }
	return left.Requests == right.Requests && left.Settled == right.Settled && left.Novel == right.Novel &&
		left.ZeroNovelty == right.ZeroNovelty && left.Conflicts == right.Conflicts && left.Recovered == right.Recovered &&
		left.Resubmissions == right.Resubmissions && left.SettledAfterRetry == right.SettledAfterRetry &&
		left.CASAttempts == right.CASAttempts && left.CASConflicts == right.CASConflicts &&
		left.CASRetries == right.CASRetries && close(left.SettledPerSecond, right.SettledPerSecond) &&
		close(left.NovelPerSecond, right.NovelPerSecond)
}
