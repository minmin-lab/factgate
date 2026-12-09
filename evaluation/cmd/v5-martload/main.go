// Command v5-martload runs the contract-v1.14 martload segment (E5: one
// final-v5-martload cell per sample) through the shared Final-V5 runner
// harness.
package main

import (
	"os"

	"taskbound.local/agent-data-gateway/evaluation/internal/experiment"
)

func main() { os.Exit(experiment.RunCommand("martload")) }
