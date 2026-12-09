// Command v5-naiveledger runs the contract-v1.14 naive exact ledger pair
// (E2, ledger level, deployment-free) through the shared Final-V5 runner
// harness.
package main

import (
	"os"

	"taskbound.local/agent-data-gateway/evaluation/internal/experiment"
)

func main() { os.Exit(experiment.RunCommand("naiveledger")) }
