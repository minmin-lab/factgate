package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	"taskbound.local/agent-data-gateway/evaluation/mutation"
)

// The E4 mutation segment (contract release v1.14): one deterministic
// execution of the frozen mutant catalogue (evaluation/mutation/mutants.json,
// patches pinned by SHA-256) against every detector suite, with PostgreSQL
// DSNs so no DSN-gated suite is skipped. One sample is the whole run; the
// evidence is the driver's report plus a per-mutant table of the suites that
// detected it.
const (
	MutationEvidenceVersion = "taskgate-final-v5-mutation-evidence-v1"
	MutationWorkload        = "mutation-catalogue-v1"
	MutationScale           = "catalogue-v1"
	MutationMode            = "all-suites"
)

// MutationRow is one mutant's line of the sealed table.
type MutationRow struct {
	ID          string   `json:"id"`
	PatchSHA256 string   `json:"patch_sha256"`
	Status      string   `json:"status"`
	FirstKiller string   `json:"first_killer,omitempty"`
	DetectedBy  []string `json:"detected_by"`
}

// MutationEvidence binds one sample to the driver's report.
type MutationEvidence struct {
	Version         string          `json:"version"`
	CatalogueSchema string          `json:"catalogue_schema"`
	CatalogueSHA256 string          `json:"catalogue_sha256"`
	Mutants         int             `json:"mutants"`
	Suites          []string        `json:"suites"`
	Rows            []MutationRow   `json:"rows"`
	StatusCounts    map[string]int  `json:"status_counts"`
	ReportSHA256    string          `json:"report_sha256"`
	Report          json.RawMessage `json:"report"`
}

// MutationRowsFromReport derives the sealed table from the driver's report.
func MutationRowsFromReport(report mutation.Report) ([]MutationRow, map[string]int) {
	rows := make([]MutationRow, 0, len(report.Mutants))
	counts := map[string]int{}
	for _, result := range report.Mutants {
		row := MutationRow{ID: result.ID, PatchSHA256: result.PatchSHA256, Status: result.Status,
			FirstKiller: result.FirstKiller, DetectedBy: []string{}}
		for _, suite := range result.Suites {
			if suite.Verdict == mutation.Killed || suite.Verdict == mutation.TimedOut {
				row.DetectedBy = append(row.DetectedBy, suite.Suite)
			}
		}
		sort.Strings(row.DetectedBy)
		counts[result.Status]++
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
	return rows, counts
}

// ValidateMutationEvidence is the fail-closed gate of the mutation sample.
// A surviving mutant is a result; an unverified patch application, a skipped
// DSN suite, a failing control or a table that differs from the report is
// not.
func ValidateMutationEvidence(sample Sample) error {
	if sample.ExperimentID != "mutation" || sample.Status != "pass" || sample.System != "taskgate" ||
		sample.WorkloadID != MutationWorkload || sample.Scale != MutationScale || sample.Mode != MutationMode {
		return errors.New("mutation validation requires the passing frozen mutation cell")
	}
	evidence := sample.MutationVerification
	if evidence == nil || evidence.Version != MutationEvidenceVersion || evidence.CatalogueSchema == "" ||
		!validSHA256(evidence.CatalogueSHA256) {
		return errors.New("mutation evidence is absent or unbound to the frozen catalogue")
	}
	digest := sha256.Sum256(evidence.Report)
	if evidence.ReportSHA256 != hex.EncodeToString(digest[:]) {
		return errors.New("mutation report digest differs from the embedded report")
	}
	var report mutation.Report
	if err := json.Unmarshal(evidence.Report, &report); err != nil {
		return fmt.Errorf("decode mutation report: %w", err)
	}
	if !report.HasDSN {
		return errors.New("the mutation run lacked PostgreSQL DSNs, so DSN-gated suites were skipped")
	}
	if report.Control.Status != mutation.ControlPassed {
		return errors.New("the unmutated control run did not pass every suite")
	}
	if len(report.Mutants) != evidence.Mutants || evidence.Mutants == 0 {
		return errors.New("the mutation report does not cover the frozen catalogue")
	}
	suites := make([]string, 0, len(report.Suites))
	for _, suite := range report.Suites {
		suites = append(suites, suite.ID)
	}
	if fmt.Sprint(suites) != fmt.Sprint(evidence.Suites) {
		return errors.New("the mutation evidence names other suites than the report")
	}
	seen := map[string]bool{}
	for _, result := range report.Mutants {
		if seen[result.ID] || !validSHA256(result.PatchSHA256) {
			return fmt.Errorf("mutant %q is duplicated or unpinned", result.ID)
		}
		seen[result.ID] = true
		if result.Status != mutation.Stillborn && (!result.Applied || !result.Reverted) {
			return fmt.Errorf("mutant %s was not verified applied and reverted", result.ID)
		}
		for _, suite := range result.Suites {
			if suite.Verdict == mutation.NotRun && result.Status != mutation.Stillborn {
				return fmt.Errorf("mutant %s: suite %s did not run", result.ID, suite.Suite)
			}
		}
	}
	rows, counts := MutationRowsFromReport(report)
	encodedRows, _ := json.Marshal(rows)
	sealedRows, _ := json.Marshal(evidence.Rows)
	encodedCounts, _ := json.Marshal(counts)
	sealedCounts, _ := json.Marshal(evidence.StatusCounts)
	if string(encodedRows) != string(sealedRows) || string(encodedCounts) != string(sealedCounts) {
		return errors.New("the sealed mutation table differs from its derivation from the report")
	}
	return nil
}
