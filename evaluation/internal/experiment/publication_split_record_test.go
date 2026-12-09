package experiment

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testdata/formal-v113-publication-05.campaign-evidence.json is a byte copy of
// the sealed v1.13 campaign record (sha256 d9db33d1...), the record the paper
// cites. The generalised reader must keep accepting it unchanged.
func TestSplitPublicationReaderAcceptsTheSealedV113Record(t *testing.T) {
	payload, err := os.ReadFile(filepath.Join("testdata", "formal-v113-publication-05.campaign-evidence.json"))
	if err != nil {
		t.Fatal(err)
	}
	if digest := sha256Hex(payload); digest != "d9db33d174162af19bae645e5e2268d4fcb8897b4b534144c4b268c817d84497" {
		t.Fatalf("fixture is not the sealed record: %s", digest)
	}
	summary, err := DecodeSplitPublicationSummary(payload)
	if err != nil {
		t.Fatalf("sealed v1.13 record refused: %v", err)
	}
	cells := summary.NonProfileCellsByExperiment()
	if summary.Record != SplitPublicationCampaignVersionV1 || summary.ProfileCells != 125 || summary.TotalCells != 172 ||
		len(cells) != 2 || cells["scale"] != 36 || cells["compiler"] != 11 {
		t.Fatalf("sealed v1.13 record read as %s %d/%d %v", summary.Record, summary.ProfileCells, summary.TotalCells, cells)
	}
	tampered := bytes.Replace(payload, []byte(`"total_cells": 172`), []byte(`"total_cells": 173`), 1)
	if bytes.Equal(tampered, payload) {
		t.Fatal("fixture layout changed; tamper did not apply")
	}
	if _, err := DecodeSplitPublicationSummary(tampered); err == nil {
		t.Fatal("a v1 record whose cells do not add up was accepted")
	}
}

func TestSplitPublicationV2RecordListsSegmentsOfAnyExperiment(t *testing.T) {
	digest := strings.Repeat("a", 64)
	sections := map[string]SplitPublicationSection{}
	var segments []SplitPublicationSegment
	for _, segment := range []SplitPublicationSegment{
		{ID: "compiler", ExperimentID: "compiler", Cells: 11},
		{ID: "grain", ExperimentID: "grain", Cells: 8},
		{ID: "scale-outcome-merkle", ExperimentID: "scale", Cells: 36},
	} {
		segment.FreshExecutions, segment.EvidenceSHA256 = 3, []string{digest}
		segments = append(segments, segment)
		sections[segment.ID] = SplitPublicationSection{ExecutionModel: "deployment_free_process", Cells: segment.Cells,
			FreshExecutions: 3, ProfileBinding: "forbidden", EvidenceSHA256: []string{digest}}
	}
	summary := NewSplitPublicationSummary("formal-x", strings.Repeat("b", 40), digest, 168, 3, []string{digest}, sections, segments)
	if err := summary.Validate(); err != nil {
		t.Fatal(err)
	}
	cells := summary.NonProfileCellsByExperiment()
	if summary.TotalCells != 223 || summary.ScaleNonProfile != 36 || summary.CompilerNonProfile != 11 || cells["grain"] != 8 {
		t.Fatalf("v2 record arithmetic: %+v %v", summary, cells)
	}
	broken := summary
	broken.DeploymentFreeSegments = append([]SplitPublicationSegment(nil), segments...)
	broken.DeploymentFreeSegments[1].Cells = 9
	if broken.Validate() == nil {
		t.Fatal("a segment that differs from its section was accepted")
	}
	legacy := summary
	legacy.ScaleNonProfile = 35
	if legacy.Validate() == nil {
		t.Fatal("v2 legacy fields that differ from the segments were accepted")
	}
}
