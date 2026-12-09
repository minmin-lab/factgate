// Command v5-grain runs the contract-v1.14 declared-grain segment (E1: one
// final-v5-grain arm per sample) through the shared Final-V5 runner harness.
package main

import (
	"os"

	"taskbound.local/agent-data-gateway/evaluation/internal/experiment"
)

func main() { os.Exit(experiment.RunCommand("grain")) }
