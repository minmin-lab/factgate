package main

import (
	"encoding/json"
	"strings"
	"testing"

	"taskbound.local/agent-data-gateway/internal/catalog"
	"taskbound.local/agent-data-gateway/internal/snapshotbundle"
)

func TestGatewayHotLimitDefaultUnchanged(t *testing.T) {
	if got := gatewayHotArtifactsLimit(snapshotbundle.ExperimentCapLift{}); got != 2<<30 {
		t.Fatalf("default Gateway HOT limit changed: %d", got)
	}
	state := newActivationState(&catalog.Catalog{SHA256: "x"}, nil, 0, gatewayHotArtifactsLimit(snapshotbundle.ExperimentCapLift{}))
	encoded, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "experiment_size_caps") {
		t.Fatalf("default activation diagnostic mentions the experiment switch: %s", encoded)
	}
}

func TestGatewayHotLimitLiftedOnlyBySwitch(t *testing.T) {
	env := map[string]string{snapshotbundle.ExperimentCapLiftEnv: "scale"}
	getenv := func(name string) string { return env[name] }
	if _, err := snapshotbundle.ExperimentCapLiftFromEnv(getenv); err == nil {
		t.Fatal("switch accepted without an experiment class")
	}
	env[snapshotbundle.ExperimentClassEnv] = "publication"
	if _, err := snapshotbundle.ExperimentCapLiftFromEnv(getenv); err == nil {
		t.Fatal("switch accepted in an undeclared publication-class run")
	}
	env[snapshotbundle.ExperimentClassEnv] = "pilot"
	lift, err := snapshotbundle.ExperimentCapLiftFromEnv(getenv)
	if err != nil || !lift.Enabled {
		t.Fatalf("pilot switch refused: %v", err)
	}
	if got := gatewayHotArtifactsLimit(lift); got != snapshotbundle.ExperimentLiftedBytes {
		t.Fatalf("lifted Gateway HOT limit = %d", got)
	}
}
