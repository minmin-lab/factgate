package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// The E1 declared-grain segment (contract release v1.14): each cell is one
// arm of evaluation/cmd/final-v5-grain (months x grain x width x caps), run
// once per fresh execution in its own disposable environment. The arm's JSON
// record is the sample's evidence; the replay distribution (5 warmups + 30
// samples per query) lives inside it.
const (
	GrainEvidenceVersion = "taskgate-final-v5-grain-evidence-v1"
	GrainRecordSchema    = "taskgate-final-v5-grain-record-v1"
	GrainReplayWarmups   = 5
	GrainReplaySamples   = 30
)

// Grain expectations of a cell.
const (
	GrainExpectPass          = "pass"
	GrainExpectSizeCapRefuse = "refused_by_size_cap"
)

// GrainArm is one cell resolved to its tool arguments and its pinned
// expectation. The expectation is what the retained pilot measured
// (review-2026-12/e1-grain-results.md): every block arm and row m1 narrow
// pass under the default caps; row m4 narrow and row m1 wide are refused at
// the 1 GiB per-dictionary cap and pass with the caps lifted.
type GrainArm struct {
	Months    int
	Grain     string
	Width     string
	LiftCaps  bool
	Expect    string
	ArmID     string
	TimeLimit string
}

// GrainCell resolves one grain cell.
func GrainCell(workload, scale, mode string) (GrainArm, bool) {
	var months int
	var width string
	switch scale {
	case "m1-narrow":
		months, width = 1, "narrow"
	case "m4-narrow":
		months, width = 4, "narrow"
	case "m12-narrow":
		months, width = 12, "narrow"
	case "m23-narrow":
		months, width = 23, "narrow"
	case "m1-wide":
		months, width = 1, "wide"
	default:
		return GrainArm{}, false
	}
	arm := GrainArm{Months: months, Width: width, TimeLimit: "2h0m0s"}
	switch {
	case workload == "grain-block-v1" && mode == "default":
		arm.Grain, arm.Expect = "block", GrainExpectPass
	case workload == "grain-row-v1" && mode == "default" && scale == "m1-narrow":
		arm.Grain, arm.Expect = "row", GrainExpectPass
	case workload == "grain-row-capped-v1" && (scale == "m4-narrow" || scale == "m1-wide") && mode == "default":
		arm.Grain, arm.Expect = "row", GrainExpectSizeCapRefuse
	case workload == "grain-row-capped-v1" && (scale == "m4-narrow" || scale == "m1-wide") && mode == "lifted":
		arm.Grain, arm.Expect, arm.LiftCaps = "row", GrainExpectPass, true
	default:
		return GrainArm{}, false
	}
	arm.ArmID = fmt.Sprintf("%s-m%d-%s", arm.Grain, arm.Months, arm.Width)
	if arm.LiftCaps {
		arm.ArmID += "-lifted"
	}
	return arm, true
}

// GrainEvidence binds one sample to its arm record.
type GrainEvidence struct {
	Version    string `json:"version"`
	ArmID      string `json:"arm_id"`
	Months     int    `json:"months"`
	Grain      string `json:"grain"`
	Width      string `json:"width"`
	CapsLifted bool   `json:"size_caps_lifted"`
	// ProcessClass is the TASKGATE_EXPERIMENT_CLASS every process of the arm
	// ran under: the campaign class of the operation.
	ProcessClass string `json:"process_class"`
	Expectation  string `json:"expectation"`
	Outcome      string `json:"outcome"`
	// RootModel and TasksOpened state what this sample is to the runner's
	// fresh-root rule: a tool run that opened TasksOpened fresh tasks (one,
	// through request_data_task and the OA, when the arm reached its
	// workload; none when it stopped earlier), counted from the record.
	RootModel    string          `json:"root_model"`
	TasksOpened  int             `json:"tasks_opened"`
	RecordSHA256 string          `json:"record_sha256"`
	Record       json.RawMessage `json:"record"`
}

// grainRecord is the subset of the tool's record the validator reads.
type grainRecord struct {
	Schema     string `json:"schema"`
	Experiment string `json:"experiment"`
	Class      string `json:"experiment_class"`
	ArmID      string `json:"arm_id"`
	Months     int    `json:"months"`
	Grain      string `json:"grain"`
	Width      string `json:"width"`
	ArmTimeout string `json:"arm_timeout"`
	CapsLifted bool   `json:"size_caps_lifted"`
	GitCommit  string `json:"git_commit"`
	Gateway    struct {
		Diagnostic map[string]any `json:"activation_diagnostic"`
	} `json:"gateway"`
	Queries []struct {
		Name              string `json:"name"`
		DependencyMatches bool   `json:"dependency_matches_independent_count"`
		Error             string `json:"error"`
		Replay            *struct {
			Warmups      int       `json:"warmups"`
			Samples      int       `json:"samples"`
			MS           []float64 `json:"ms"`
			ChargedTotal struct {
				Release, Dependency, Outcome int64
			} `json:"charged_total"`
			Truncated string `json:"truncated"`
		} `json:"replay"`
	} `json:"queries"`
	Outcome struct {
		Status string `json:"status"`
		Phase  string `json:"phase"`
		Error  string `json:"error"`
	} `json:"outcome"`
}

// GrainOutcome classifies a record against the cell's expectation.
func GrainOutcome(record []byte) (string, error) {
	var rec grainRecord
	if err := json.Unmarshal(record, &rec); err != nil {
		return "", err
	}
	switch {
	case rec.Outcome.Status == "pass":
		return GrainExpectPass, nil
	case rec.Outcome.Status == "fail" && rec.Outcome.Phase == "compile" &&
		strings.Contains(rec.Outcome.Error, "snapshot publication size limit exceeded"):
		return GrainExpectSizeCapRefuse, nil
	case rec.Outcome.Status == "fail":
		return "failed_at_" + rec.Outcome.Phase, nil
	}
	return "", errors.New("grain record has no outcome")
}

// ValidateGrainEvidence is the fail-closed gate of one grain sample.
func ValidateGrainEvidence(sample Sample) error {
	if sample.ExperimentID != "grain" || sample.Status != "pass" || sample.System != "taskgate" {
		return errors.New("grain validation requires a passing grain sample")
	}
	arm, ok := GrainCell(sample.WorkloadID, sample.Scale, sample.Mode)
	evidence := sample.GrainVerification
	if !ok || evidence == nil || evidence.Version != GrainEvidenceVersion {
		return errors.New("grain sample is outside the frozen arm matrix or lacks its evidence")
	}
	digest := sha256.Sum256(evidence.Record)
	if evidence.RecordSHA256 != hex.EncodeToString(digest[:]) {
		return errors.New("grain record digest differs from the embedded record")
	}
	opened, err := GrainTasksOpened(evidence.Record)
	if err != nil {
		return err
	}
	if evidence.RootModel != GrainToolManagedRoots || evidence.TasksOpened != opened {
		return fmt.Errorf("grain evidence claims %d tasks under root model %q; the record opened %d",
			evidence.TasksOpened, evidence.RootModel, opened)
	}
	var rec grainRecord
	if err := json.Unmarshal(evidence.Record, &rec); err != nil {
		return fmt.Errorf("decode grain record: %w", err)
	}
	if rec.Schema != GrainRecordSchema || rec.Experiment != "grain" || rec.ArmID != arm.ArmID ||
		rec.Months != arm.Months || rec.Grain != arm.Grain || rec.Width != arm.Width || rec.ArmTimeout != arm.TimeLimit ||
		evidence.ArmID != arm.ArmID || evidence.Months != arm.Months || evidence.Grain != arm.Grain ||
		evidence.Width != arm.Width || evidence.Expectation != arm.Expect {
		return errors.New("grain record names another arm")
	}
	// The cap switch is lifted for exactly the cells whose mode says so, the
	// record says so, and the evidence says so.
	if rec.CapsLifted != arm.LiftCaps || evidence.CapsLifted != arm.LiftCaps {
		return errors.New("grain size-cap state differs from the cell")
	}
	if (rec.Class != "pilot" && rec.Class != "publication") || rec.Class != evidence.ProcessClass {
		return errors.New("the grain arm's processes ran outside the operation's campaign class")
	}
	outcome, err := GrainOutcome(evidence.Record)
	if err != nil {
		return err
	}
	if evidence.Outcome != outcome || outcome != arm.Expect {
		return fmt.Errorf("grain arm %s ended %q, the cell expects %q", arm.ArmID, outcome, arm.Expect)
	}
	if outcome != GrainExpectPass {
		return nil
	}
	if lifted, found := rec.Gateway.Diagnostic["experiment_size_caps_lifted"]; (found && lifted != true) || found != arm.LiftCaps {
		return errors.New("the Gateway activation diagnostic disagrees with the cell's size-cap state")
	}
	if len(rec.Queries) == 0 {
		return errors.New("a passing grain arm ran no query")
	}
	for _, query := range rec.Queries {
		replay := query.Replay
		if !query.DependencyMatches || query.Error != "" || replay == nil || replay.Truncated != "" ||
			replay.Warmups != GrainReplayWarmups || replay.Samples != GrainReplaySamples ||
			len(replay.MS) != GrainReplaySamples || replay.ChargedTotal.Release != 0 ||
			replay.ChargedTotal.Dependency != 0 || replay.ChargedTotal.Outcome != 0 {
			return fmt.Errorf("grain query %s lacks its independent count or a complete uncharged replay", query.Name)
		}
	}
	return nil
}

// GrainToolManagedRoots is the root model of every grain sample.
const GrainToolManagedRoots = "tool_managed_fresh_tasks"

// GrainTasksOpened counts the tasks a grain record says the arm opened.
func GrainTasksOpened(record []byte) (int, error) {
	var rec struct {
		Task map[string]any `json:"task"`
	}
	if err := json.Unmarshal(record, &rec); err != nil {
		return 0, err
	}
	if id, _ := rec.Task["task_id"].(string); id != "" {
		return 1, nil
	}
	return 0, nil
}
