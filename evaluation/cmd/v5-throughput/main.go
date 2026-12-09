// Command v5-throughput runs the contract-v1.14 throughput experiment (one
// concurrent round per sample on the benign-x4 route) through the shared
// Final-V5 runner harness.
package main

import (
	"os"

	"taskbound.local/agent-data-gateway/evaluation/internal/experiment"
)

func main() { os.Exit(experiment.RunCommand("throughput")) }
