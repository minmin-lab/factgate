package finalv5counter

import (
	"bytes"
	"testing"
)

func TestLegitCorpusMatchesRebuild(t *testing.T) {
	manifest, err := BuildLegitManifest()
	if err != nil {
		t.Fatal(err)
	}
	rebuilt, err := EncodeLegitManifest(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(rebuilt, legitBytes) {
		t.Fatal("embedded legit corpus differs from a fresh rebuild; run go run ./evaluation/cmd/counter-comparator-corpus")
	}
	if _, err := LoadLegit(); err != nil {
		t.Fatal(err)
	}
}

// The a-priori legit table: the resource counters admit every legitimate
// statement; the exact arm, whose Dependency floor the three receipt pages
// already fill, refuses the amount questions. Pinned so the measured column
// cannot drift silently.
func TestLegitCorpusClaims(t *testing.T) {
	manifest, err := LoadLegit()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][2]int{"exact": {5, 7}, "rows": {12, 0}, "queries": {12, 0}}
	for _, arm := range LegitArms {
		trace, err := manifest.Trace(arm)
		if err != nil {
			t.Fatal(err)
		}
		if got := [2]int{trace.AcceptedSteps, trace.RefusedSteps}; got != want[arm] {
			t.Fatalf("%s legit accepted/refused = %v, want %v", arm, got, want[arm])
		}
		for _, step := range trace.Steps {
			if !step.Accepted && step.RefusalKind != "exposure" {
				t.Fatalf("%s legit step %s refused as %q", arm, step.StepID, step.RefusalKind)
			}
		}
	}
	if len(manifest.Statements) != 12 {
		t.Fatalf("legit corpus has %d statements", len(manifest.Statements))
	}
}
