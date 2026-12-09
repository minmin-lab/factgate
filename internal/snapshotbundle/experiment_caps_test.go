package snapshotbundle

import (
	"strings"
	"testing"
)

func envOf(values map[string]string) func(string) string {
	return func(name string) string { return values[name] }
}

func TestExperimentCapLiftDefaultIsUnchanged(t *testing.T) {
	for _, env := range []map[string]string{
		{},
		{ExperimentCapLiftEnv: "  "},
		{ExperimentClassEnv: "pilot"},
		{ExperimentClassEnv: "publication"},
	} {
		lift, err := ExperimentCapLiftFromEnv(envOf(env))
		if err != nil || lift.Enabled || lift.Banner() != "" {
			t.Fatalf("env %v: lift=%+v err=%v", env, lift, err)
		}
		if got := lift.PublicationLimits(); got != DefaultPublicationLimits() || got.CapsLifted() {
			t.Fatalf("env %v: limits %+v differ from the defaults", env, got)
		}
	}
	defaults := DefaultPublicationLimits()
	if defaults.MaxBytes != 16<<30 || defaults.MaxHotBytes != 1024<<20 || defaults.CapsLifted() {
		t.Fatalf("default publication limits changed: %+v", defaults)
	}
	maxBytes, maxHot := defaults.ceilings()
	if maxBytes != maxPublishedBytes || maxHot != maxHotPublishedBytes {
		t.Fatal("default ceilings changed")
	}
}

func TestExperimentCapLiftFailsClosed(t *testing.T) {
	cases := map[string]map[string]string{
		"no class":           {ExperimentCapLiftEnv: "grain"},
		"production class":   {ExperimentCapLiftEnv: "grain", ExperimentClassEnv: "production"},
		"publication class":  {ExperimentCapLiftEnv: "scale", ExperimentClassEnv: "publication"},
		"boolean value":      {ExperimentCapLiftEnv: "1", ExperimentClassEnv: "pilot"},
		"true value":         {ExperimentCapLiftEnv: "TRUE", ExperimentClassEnv: "pilot"},
		"injected separator": {ExperimentCapLiftEnv: "grain;x", ExperimentClassEnv: "pilot"},
	}
	for name, env := range cases {
		lift, err := ExperimentCapLiftFromEnv(envOf(env))
		if err == nil || lift.Enabled || lift.PublicationLimits().CapsLifted() {
			t.Fatalf("%s: switch accepted: %+v", name, lift)
		}
		if !strings.Contains(err.Error(), ExperimentCapLiftEnv) {
			t.Fatalf("%s: error does not name the switch: %v", name, err)
		}
	}
}

func TestExperimentCapLiftPublicationNeedsDeclaration(t *testing.T) {
	env := envOf(map[string]string{ExperimentCapLiftEnv: "scale", ExperimentClassEnv: "publication"})
	if _, err := ExperimentCapLiftFromEnv(env); err == nil || !strings.Contains(err.Error(), "publication-class") {
		t.Fatalf("undeclared publication experiment accepted: %v", err)
	}
	capLiftPublicationExperiments["scale"] = true
	defer delete(capLiftPublicationExperiments, "scale")
	lift, err := ExperimentCapLiftFromEnv(env)
	if err != nil || !lift.Enabled || lift.Class != "publication" {
		t.Fatalf("declared publication experiment refused: %+v %v", lift, err)
	}
}

// Contract release v1.14 declares exactly one publication experiment that
// lifts the caps: the deployment-free grain segment (E1).
func TestExperimentCapLiftPublicationAllowListIsGrainOnly(t *testing.T) {
	if len(capLiftPublicationExperiments) != 1 || !capLiftPublicationExperiments["grain"] {
		t.Fatalf("publication allow-list = %v, want exactly grain", capLiftPublicationExperiments)
	}
	lift, err := ExperimentCapLiftFromEnv(envOf(map[string]string{ExperimentCapLiftEnv: "grain",
		ExperimentClassEnv: "publication"}))
	if err != nil || !lift.Enabled || lift.Class != "publication" || !lift.PublicationLimits().CapsLifted() {
		t.Fatalf("grain publication lift refused: %+v %v", lift, err)
	}
}

func TestExperimentCapLiftPilotLiftsLimits(t *testing.T) {
	lift, err := ExperimentCapLiftFromEnv(envOf(map[string]string{ExperimentCapLiftEnv: "grain", ExperimentClassEnv: "pilot"}))
	if err != nil || !lift.Enabled || lift.Experiment != "grain" {
		t.Fatalf("pilot switch refused: %+v %v", lift, err)
	}
	limits := lift.PublicationLimits()
	if !limits.CapsLifted() || limits.MaxBytes != ExperimentLiftedBytes || limits.MaxHotBytes != ExperimentLiftedBytes {
		t.Fatalf("lifted limits wrong: %+v", limits)
	}
	if !strings.Contains(lift.Banner(), "LIFTED") || !strings.Contains(lift.Banner(), "experiment=grain") {
		t.Fatalf("banner does not state the lift: %q", lift.Banner())
	}
	// A caller cannot forge lifted ceilings by writing large numbers into the
	// exported fields: only the switch sets the unexported marker.
	forged := PublicationLimits{MaxBytes: ExperimentLiftedBytes, MaxHotBytes: ExperimentLiftedBytes}
	if _, err := CompileOwnedToDirectory(&CompilerInput{}, t.TempDir(), forged); err == nil ||
		!strings.Contains(err.Error(), "limits are invalid") {
		t.Fatalf("forged lifted limits accepted: %v", err)
	}
}
