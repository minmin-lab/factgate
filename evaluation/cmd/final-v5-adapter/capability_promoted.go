package main

import (
	"io/fs"

	"gopkg.in/yaml.v3"

	finalv5contractfs "taskbound.local/agent-data-gateway/evaluation/final-v5-wsl2"
	"taskbound.local/agent-data-gateway/evaluation/internal/experiment"
)

// Contract release v1.14 promotes registered pilot experiments into the
// frozen protocol (contracts/AMENDMENT-v1.14.md). Their publication
// requirements are read from the protocol this binary embeds rather than
// copied here, and a cell counts as implemented only when the experiment's
// real cell predicate (the one Execute dispatches on) accepts it.
var promotedPublicationExperiments = []string{"scale7", "compare7", "counter", "adversary", "throughput", "grain", "mutation", "naiveledger", "martload"}

// embeddedProtocolRequirements expands one frozen workload profile of the
// embedded protocol. An unreadable or absent profile yields no requirement,
// which keeps the capability false.
func embeddedProtocolRequirements(profile string) []publicationCell {
	payload, err := fs.ReadFile(finalv5contractfs.FS, "protocol/workloads-v1.yaml")
	if err != nil {
		return nil
	}
	var manifest struct {
		Profiles map[string]struct {
			Workloads []struct {
				ID     string   `yaml:"id"`
				Scales []string `yaml:"scales"`
				Modes  []string `yaml:"modes"`
			} `yaml:"workloads"`
		} `yaml:"profiles"`
	}
	if yaml.Unmarshal(payload, &manifest) != nil {
		return nil
	}
	var workloads []publicationWorkload
	for _, workload := range manifest.Profiles[profile].Workloads {
		workloads = append(workloads, publicationWorkload{ID: workload.ID, Scales: workload.Scales, Modes: workload.Modes})
	}
	return expandPublicationWorkloads(workloads)
}

func promotedCellImplemented(experimentID string, cell publicationCell) bool {
	operation := experiment.AdapterOperation{ExperimentID: experimentID, WorkloadID: cell.WorkloadID,
		Scale: cell.Scale, Mode: cell.Mode}
	switch experimentID {
	case "scale7":
		return validScale7Cell(operation)
	case "compare7":
		return validCompare7Cell(operation)
	case "counter":
		return validCounterCell(operation)
	case "adversary":
		return validAdversaryCell(operation)
	case "throughput":
		return validThroughputCell(operation)
	case "grain":
		return validGrainCell(operation)
	case "mutation":
		return validMutationCell(operation)
	case "naiveledger":
		return validNaiveLedgerCell(operation)
	case "martload":
		return validMartloadCell(operation)
	default:
		return false
	}
}

func init() {
	for _, experimentID := range promotedPublicationExperiments {
		required := embeddedProtocolRequirements(experimentID)
		var implemented []publicationCell
		for _, cell := range required {
			if promotedCellImplemented(experimentID, cell) {
				implemented = append(implemented, cell)
			}
		}
		publicationCoverageGates[experimentID] = publicationProfileCoverage{required: required, implemented: implemented}
	}
}
