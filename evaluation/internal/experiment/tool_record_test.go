package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Regression (np-reh-05, 2026-12-03): the adapters digested a tool record's
// file bytes, the JSONL retains the record compacted, and the publication
// validators digest what is retained -- so every grain, martload and mutation
// sample of a publication campaign was refused at the split. The fixtures are
// a real grain sample line of the rehearsal and the tool's retained record.
func TestToolRecordDigestSurvivesTheRawJSONL(t *testing.T) {
	file, err := os.ReadFile(filepath.Join("testdata", "np-reh-05-grain-record.json"))
	if err != nil {
		t.Fatal(err)
	}
	rehearsal, err := ReadSamples([]string{filepath.Join("testdata", "np-reh-05-grain-sample.jsonl")})
	if err != nil || len(rehearsal) != 1 || rehearsal[0].GrainVerification == nil {
		t.Fatalf("fixture: %v", err)
	}
	sample := rehearsal[0]
	fileSum := sha256.Sum256(file)
	if sample.GrainVerification.RecordSHA256 != hex.EncodeToString(fileSum[:]) {
		t.Fatal("fixture: the rehearsal digest is not the file digest")
	}
	// As the rehearsal wrote it: refused.
	if err := ValidateGrainEvidence(sample); err == nil || !strings.Contains(err.Error(), "record digest differs") {
		t.Fatalf("the pre-fix sample was not refused for its digest: %v", err)
	}
	// As the fixed adapter writes it, through the JSONL round trip.
	canonical, digest, err := CanonicalToolRecord(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(canonical) != string(sample.GrainVerification.Record) {
		t.Fatal("the canonical record is not what the JSONL retains")
	}
	again, againDigest, err := CanonicalToolRecord(canonical)
	if err != nil || string(again) != string(canonical) || againDigest != digest {
		t.Fatal("canonicalising is not idempotent")
	}
	sample.GrainVerification.Record, sample.GrainVerification.RecordSHA256 = canonical, digest
	line, err := json.Marshal(sample)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "execution-01.jsonl")
	if err := os.WriteFile(path, append(line, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	read, err := ReadSamples([]string{path})
	if err != nil || len(read) != 1 {
		t.Fatal(err)
	}
	if reasons, failed := validateExperimentEvidence(read[0]); failed || len(reasons) != 0 {
		t.Fatalf("a fixed grain sample is refused as publication evidence: %v", reasons)
	}
	if _, _, err := CanonicalToolRecord([]byte("{not json")); err == nil {
		t.Fatal("an invalid tool record was accepted")
	}
}

// A tool-record segment has no canonical query result; every other non-compiler
// pass sample still needs one.
func TestCanonicalResultDigestExemptsOnlyToolRecordSegments(t *testing.T) {
	for _, experimentID := range []string{"grain", "martload", "mutation"} {
		reasons, _ := validateExperimentEvidence(Sample{ExperimentID: experimentID, Status: "pass", System: "taskgate"})
		if strings.Contains(strings.Join(reasons, "\n"), "lacks canonical result digest") {
			t.Fatalf("%s is held to a query result digest", experimentID)
		}
	}
	for _, experimentID := range []string{"naiveledger", "baseline", "throughput"} {
		reasons, _ := validateExperimentEvidence(Sample{ExperimentID: experimentID, Status: "pass", System: "taskgate"})
		if !strings.Contains(strings.Join(reasons, "\n"), "lacks canonical result digest") {
			t.Fatalf("%s lost its result digest requirement", experimentID)
		}
	}
}

// The three tool-record adapters embed and digest the canonical record.
func TestToolRecordAdaptersDigestTheCanonicalRecord(t *testing.T) {
	for file, raw := range map[string]string{"grain.go": "record", "martload.go": "record", "mutation.go": "reportBytes"} {
		payload, err := os.ReadFile(filepath.Join("..", "..", "cmd", "final-v5-adapter", file))
		if err != nil {
			t.Fatal(err)
		}
		text := string(payload)
		if !strings.Contains(text, "experiment.CanonicalToolRecord("+raw+")") || strings.Contains(text, "sha256.Sum256("+raw+")") {
			t.Fatalf("%s does not embed and digest the canonical tool record", file)
		}
	}
}
