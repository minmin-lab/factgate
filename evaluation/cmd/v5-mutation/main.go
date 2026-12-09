// Command v5-mutation runs the contract-v1.14 mutation segment (E4: the whole
// frozen mutant catalogue as one sample) through the shared Final-V5 runner
// harness.
package main

import (
	"os"

	"taskbound.local/agent-data-gateway/evaluation/internal/experiment"
)

func main() { os.Exit(experiment.RunCommand("mutation")) }
