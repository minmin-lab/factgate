package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"taskbound.local/agent-data-gateway/evaluation/mutation"
)

// The retained E4b report (evaluation/mutation/results-e4b, all ten suites
// with PostgreSQL DSNs) is the shape a sealed mutation sample carries.
func mutationSample(t *testing.T, reportBytes []byte) Sample {
	t.Helper()
	var report mutation.Report
	if err := json.Unmarshal(reportBytes, &report); err != nil {
		t.Fatal(err)
	}
	rows, counts := MutationRowsFromReport(report)
	suites := []string{}
	for _, suite := range report.Suites {
		suites = append(suites, suite.ID)
	}
	catalogue, err := os.ReadFile(filepath.Join("..", "..", "mutation", "mutants.json"))
	if err != nil {
		t.Fatal(err)
	}
	catalogueDigest, reportDigest := sha256.Sum256(catalogue), sha256.Sum256(reportBytes)
	return Sample{ExperimentID: "mutation", WorkloadID: MutationWorkload, Scale: MutationScale, Mode: MutationMode,
		System: "taskgate", Status: "pass", MutationVerification: &MutationEvidence{Version: MutationEvidenceVersion,
			CatalogueSchema: "factgate-mutation-catalogue-v1", CatalogueSHA256: hex.EncodeToString(catalogueDigest[:]),
			Mutants: len(report.Mutants), Suites: suites, Rows: rows, StatusCounts: counts,
			ReportSHA256: hex.EncodeToString(reportDigest[:]), Report: reportBytes}}
}

func TestMutationValidatorOnRetainedReport(t *testing.T) {
	reportBytes, err := os.ReadFile(filepath.Join("..", "..", "mutation", "results-e4b", "results.json"))
	if err != nil {
		t.Fatal(err)
	}
	sample := mutationSample(t, reportBytes)
	if err := ValidateMutationEvidence(sample); err != nil {
		t.Fatal(err)
	}
	if sample.MutationVerification.Mutants != 50 || len(sample.MutationVerification.Rows) != 50 {
		t.Fatalf("retained catalogue has %d mutants", sample.MutationVerification.Mutants)
	}
	// A survivor is a result: forging a kill in the sealed table is not.
	sample.MutationVerification.Rows[0].Status = mutation.Survived
	if err := ValidateMutationEvidence(sample); err == nil {
		t.Fatal("a sealed table that differs from the report was accepted")
	}
	// A run without DSNs skipped suites and is refused.
	var raw map[string]any
	if err := json.Unmarshal(reportBytes, &raw); err != nil {
		t.Fatal(err)
	}
	raw["has_postgresql_dsn"] = false
	noDSN, _ := json.Marshal(raw)
	if err := ValidateMutationEvidence(mutationSample(t, noDSN)); err == nil {
		t.Fatal("a report without PostgreSQL DSNs was accepted")
	}
}
