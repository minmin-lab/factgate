package finalv5profile

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// PublicationShapeRecord names the derived shape of one formal publication
// campaign: which profiles deploy, how many cells each segment carries, how
// many fresh executions and records close the denominator, and how many
// measured samples that implies.
//
// Every number here is derived from the frozen protocol
// (protocol/protocol-v1.yaml, protocol/workloads-v1.yaml), the Contract Index
// release, the source-controlled profile registry and the RQ5 coordinate map.
// The planner, the zero-deployment dry gate, the split finalizer, the launcher
// and the seal script all compare against this one derivation instead of
// carrying their own literals, so changing the protocol changes the campaign
// rather than tripping five copies of "172".
const PublicationShapeRecord = "taskgate-final-v5-publication-campaign-shape-v1"

// PublicationShapeSourcePath is the committed, generated copy of the shape.
// The paper macro pipeline (Python, no YAML parser) reads the protocol through
// it; final-v5-campaign-plan -verify-shape proves it regenerates byte-for-byte.
const PublicationShapeSourcePath = "evaluation/final-v5-wsl2/profiles/publication-campaign-shape-v1.json"

const (
	protocolDocumentSourcePath = "evaluation/final-v5-wsl2/protocol/protocol-v1.yaml"
	workloadManifestSourcePath = "evaluation/final-v5-wsl2/protocol/workloads-v1.yaml"
	contractIndexSourcePath    = "evaluation/final-v5-wsl2/contracts/index-v1.json"
	// RegistrySourcePath is the generated profile registry.
	RegistrySourcePath = "config/profiles/registry.json"
)

// deploymentFreeSegment declares which frozen protocol workloads execute
// without a Catalog-bound profile deployment. A segment selects a whole
// protocol profile (workload == "") or one workload of it. This is a
// declaration of execution model, not a count: the cells, their replicate
// contract and the fresh executions all come from the protocol.
type deploymentFreeSegment struct {
	id, experiment, protocolProfile, workload string
}

var deploymentFreeSegments = []deploymentFreeSegment{
	{id: "compiler", experiment: "compiler", protocolProfile: "compiler"},
	{id: "scale-kernel-storage", experiment: "scale", protocolProfile: "scale-extreme"},
	{id: "scale-outcome-merkle", experiment: "scale", protocolProfile: "scale", workload: "outcome-merkle"},
	// v1.14 extension: the naive exact ledger paired with the production
	// Outcome-set ledger on the same footprints (E2, ledger level).
	{id: "naiveledger", experiment: "naiveledger", protocolProfile: "naiveledger"},
	// v1.14 extension: declared accounting grain (E1), wrapping final-v5-grain.
	{id: "grain", experiment: "grain", protocolProfile: "grain"},
	// v1.14 extension: the mutant catalogue (E4), one deterministic execution.
	{id: "mutation", experiment: "mutation", protocolProfile: "mutation"},
	// v1.14 extension: the reporting-mart workload (E5).
	{id: "martload", experiment: "martload", protocolProfile: "martload"},
}

// DeploymentFreeSegment is the exported view of one deployment-free segment
// declaration; Workload is empty when the segment selects the whole profile.
type DeploymentFreeSegment struct {
	ID, ExperimentID, ProtocolProfile, Workload string
}

// DeploymentFreeSegmentsOf returns the deployment-free segments that select
// workloads of one frozen protocol profile. It is the single declaration the
// shape, the planner and the deployment-free selection validator read.
func DeploymentFreeSegmentsOf(protocolProfile string) []DeploymentFreeSegment {
	var out []DeploymentFreeSegment
	for _, segment := range deploymentFreeSegments {
		if segment.protocolProfile == protocolProfile {
			out = append(out, DeploymentFreeSegment{ID: segment.id, ExperimentID: segment.experiment,
				ProtocolProfile: segment.protocolProfile, Workload: segment.workload})
		}
	}
	return out
}

// protocolExperimentID maps a frozen workload profile to the experiment ID its
// cells carry. Only the withdrawn scale-extreme profile differs.
func protocolExperimentID(profile string) string {
	if profile == "scale-extreme" {
		return "scale"
	}
	return profile
}

// ShapeExperiment is one frozen protocol workload profile.
type ShapeExperiment struct {
	ExperimentID           string   `json:"experiment_id"`
	ProtocolProfile        string   `json:"protocol_profile"`
	ReplicateContract      string   `json:"replicate_contract"`
	ProcessReplicates      int      `json:"process_replicates"`
	WarmupsPerCell         int      `json:"warmups_per_cell_per_process"`
	MeasuredSamplesPerCell int      `json:"measured_samples_per_cell_per_process"`
	Cells                  []string `json:"cells"`
	ProfileCells           int      `json:"profile_cells"`
	NonProfileCells        int      `json:"non_profile_cells"`
	MeasuredSamples        int      `json:"measured_samples"`
}

// ShapeDeployment is one profile that the publication campaign deploys.
type ShapeDeployment struct {
	Alias           string   `json:"alias"`
	Experiments     []string `json:"experiments"`
	Cells           int      `json:"cells"`
	MeasuredSamples int      `json:"measured_samples"`
	// PilotOnlyCells counts registered cells of this profile that the frozen
	// protocol does not admit (for example the benign trace on the profile
	// that carries the throughput experiment). A publication deployment
	// never runs them; they stay pilot-runnable.
	PilotOnlyCells int `json:"pilot_only_cells,omitempty"`
}

// ShapeSegment is one deployment-free sub-campaign.
type ShapeSegment struct {
	ID                     string `json:"id"`
	ExperimentID           string `json:"experiment_id"`
	ProtocolProfile        string `json:"protocol_profile"`
	Cells                  int    `json:"cells"`
	ProcessReplicates      int    `json:"process_replicates"`
	WarmupsPerCell         int    `json:"warmups_per_cell_per_process"`
	MeasuredSamplesPerCell int    `json:"measured_samples_per_cell_per_process"`
	MeasuredSamples        int    `json:"measured_samples"`
	// FreshExecutions is present only when the segment's replicate contract
	// overrides the campaign's fresh executions.
	FreshExecutions int `json:"fresh_executions,omitempty"`
}

// Executions is the segment's number of fresh executions.
func (segment ShapeSegment) Executions(campaignFresh int) int {
	if segment.FreshExecutions > 0 {
		return segment.FreshExecutions
	}
	return campaignFresh
}

// PublicationShape is the derived campaign shape. See PublicationShapeRecord.
type PublicationShape struct {
	SchemaVersion               int               `json:"schema_version"`
	Record                      string            `json:"record"`
	ContractRelease             string            `json:"contract_release"`
	ProtocolSHA256              string            `json:"protocol_sha256"`
	WorkloadManifestSHA256      string            `json:"workload_manifest_sha256"`
	FreshExecutions             int               `json:"fresh_executions"`
	Experiments                 []ShapeExperiment `json:"experiments"`
	Deployments                 []ShapeDeployment `json:"deployments"`
	DeploymentFreeSegments      []ShapeSegment    `json:"deployment_free_segments"`
	ProfileDeployments          int               `json:"profile_deployments"`
	DeploymentRecords           int               `json:"deployment_records"`
	DeploymentFreeExecutions    int               `json:"deployment_free_executions"`
	ProfileCells                int               `json:"profile_cells"`
	NonProfileCells             int               `json:"non_profile_cells"`
	NonProfileCellsByExperiment map[string]int    `json:"non_profile_cells_by_experiment"`
	TotalCells                  int               `json:"total_cells"`
	ProfileMeasuredSamples      int               `json:"profile_measured_samples"`
	NonProfileMeasuredSamples   int               `json:"non_profile_measured_samples"`
	MeasuredSamples             int               `json:"measured_samples"`
}

// Segment returns the deployment-free segment with the given ID.
func (shape PublicationShape) Segment(id string) (ShapeSegment, bool) {
	for _, segment := range shape.DeploymentFreeSegments {
		if segment.ID == id {
			return segment, true
		}
	}
	return ShapeSegment{}, false
}

// ExperimentIDs returns the protocol experiment IDs, sorted.
func (shape PublicationShape) ExperimentIDs() []string {
	seen := map[string]bool{}
	var ids []string
	for _, experiment := range shape.Experiments {
		if !seen[experiment.ExperimentID] {
			seen[experiment.ExperimentID] = true
			ids = append(ids, experiment.ExperimentID)
		}
	}
	sort.Strings(ids)
	return ids
}

// PublicationInputs is everything a publication-class plan is built from.
type PublicationInputs struct {
	Shape PublicationShape
	// Registry is the profile registry scoped to the protocol: only profiles
	// whose every cell is a frozen protocol cell remain.
	Registry            Registry
	Required            []string
	NonProfile          map[string]bool
	NonProfileCampaigns []PlannedNonProfileCampaign
	ProtocolExperiments map[string]bool
}

type frozenReplicate struct {
	Profiles        []string `yaml:"profiles"`
	Processes       int      `yaml:"process_replicates"`
	Warmups         int      `yaml:"warmups_per_cell_per_process"`
	MeasuredSamples int      `yaml:"measured_samples_per_cell_per_process"`
	// FreshExecutions overrides publication_deployments for a contract whose
	// cells are all deployment-free (v1.14: the deterministic mutation
	// segment runs once). Zero means the campaign's fresh executions.
	FreshExecutions int `yaml:"fresh_executions"`
}

type frozenWorkload struct {
	ID     string   `yaml:"id"`
	Scales []string `yaml:"scales"`
	Modes  []string `yaml:"modes"`
}

// LoadRegistry reads the generated profile registry under root.
func LoadRegistry(root string) (Registry, string, error) {
	payload, err := os.ReadFile(filepath.Join(root, RegistrySourcePath))
	if err != nil {
		return Registry{}, "", fmt.Errorf("read profile registry: %w", err)
	}
	var registry Registry
	if err := json.Unmarshal(payload, &registry); err != nil {
		return Registry{}, "", fmt.Errorf("decode profile registry: %w", err)
	}
	digest := sha256.Sum256(payload)
	return registry, hex.EncodeToString(digest[:]), nil
}

// DerivePublicationShape loads the frozen protocol and registry under root and
// returns the derived publication shape.
func DerivePublicationShape(root string) (PublicationShape, error) {
	registry, _, err := LoadRegistry(root)
	if err != nil {
		return PublicationShape{}, err
	}
	inputs, err := LoadPublicationInputs(root, registry)
	if err != nil {
		return PublicationShape{}, err
	}
	return inputs.Shape, nil
}

// LoadPublicationInputs is the single derivation of the publication campaign
// from the frozen protocol. It scopes the registry to the protocol, assigns
// deployment-free cells to their segments, and computes the shape.
func LoadPublicationInputs(root string, registry Registry) (PublicationInputs, error) {
	var inputs PublicationInputs
	workloadBytes, err := os.ReadFile(filepath.Join(root, workloadManifestSourcePath))
	if err != nil {
		return inputs, errors.New("decode frozen publication workload profiles")
	}
	var workloads struct {
		SchemaVersion int `yaml:"schema_version"`
		Profiles      map[string]struct {
			Workloads []frozenWorkload `yaml:"workloads"`
		} `yaml:"profiles"`
	}
	if yaml.Unmarshal(workloadBytes, &workloads) != nil || workloads.SchemaVersion != 2 || len(workloads.Profiles) == 0 {
		return inputs, errors.New("decode frozen publication workload profiles")
	}
	protocolBytes, err := os.ReadFile(filepath.Join(root, protocolDocumentSourcePath))
	if err != nil {
		return inputs, errors.New("decode frozen publication replicate contracts")
	}
	var protocol struct {
		Campaign struct {
			PublicationDeployments int                        `yaml:"publication_deployments"`
			Contracts              map[string]frozenReplicate `yaml:"replicate_contracts"`
			FinalizerExperiments   []string                   `yaml:"campaign_finalizer_requires_experiments"`
		} `yaml:"campaign"`
	}
	if yaml.Unmarshal(protocolBytes, &protocol) != nil || protocol.Campaign.PublicationDeployments < 1 {
		return inputs, errors.New("decode frozen publication replicate contracts")
	}
	indexBytes, err := os.ReadFile(filepath.Join(root, contractIndexSourcePath))
	if err != nil {
		return inputs, fmt.Errorf("read Contract Index: %w", err)
	}
	var index struct {
		ContractRelease string `json:"contract_release"`
	}
	if json.Unmarshal(indexBytes, &index) != nil || index.ContractRelease == "" {
		return inputs, errors.New("decode Contract Index release")
	}
	if registry.ContractRelease != index.ContractRelease {
		return inputs, fmt.Errorf("profile registry names contract release %q, Contract Index names %q",
			registry.ContractRelease, index.ContractRelease)
	}
	rq5Map, _, err := LoadRQ5WorkloadCellMap(filepath.Join(root, RQ5WorkloadCellMapSourcePath))
	if err != nil {
		return inputs, err
	}
	fresh := protocol.Campaign.PublicationDeployments

	contracts := map[string]string{}
	contractByProfile := map[string]frozenReplicate{}
	for name, contract := range protocol.Campaign.Contracts {
		for _, profile := range contract.Profiles {
			if _, duplicate := contractByProfile[profile]; duplicate {
				return inputs, fmt.Errorf("frozen profile %s belongs to multiple replicate contracts", profile)
			}
			contracts[profile] = name
			contractByProfile[profile] = contract
		}
	}

	profileNames := make([]string, 0, len(workloads.Profiles))
	for name := range workloads.Profiles {
		profileNames = append(profileNames, name)
	}
	sort.Strings(profileNames)

	shape := PublicationShape{
		SchemaVersion: 1, Record: PublicationShapeRecord, ContractRelease: index.ContractRelease,
		ProtocolSHA256: sha256Hex(protocolBytes), WorkloadManifestSHA256: sha256Hex(workloadBytes),
		FreshExecutions: fresh, NonProfileCellsByExperiment: map[string]int{},
	}
	protocolExperiments := map[string]bool{}
	protocolCells := map[string]bool{}
	cellSamples := map[string]int{}
	nonProfile := map[string]bool{}
	type segmentKey struct{ id, experiment, profile string }
	segmentCells := map[segmentKey][]string{}
	var required []string
	for _, profileName := range profileNames {
		contract, ok := contractByProfile[profileName]
		if !ok || contract.Processes < 1 || contract.MeasuredSamples < 1 || contract.Warmups < 0 {
			return inputs, fmt.Errorf("frozen profile %s lacks a valid replicate contract", profileName)
		}
		experimentID := protocolExperimentID(profileName)
		protocolExperiments[experimentID] = true
		entry := ShapeExperiment{
			ExperimentID: experimentID, ProtocolProfile: profileName, ReplicateContract: contracts[profileName],
			ProcessReplicates: contract.Processes, WarmupsPerCell: contract.Warmups,
			MeasuredSamplesPerCell: contract.MeasuredSamples,
		}
		contractFresh := fresh
		if contract.FreshExecutions != 0 {
			if contract.FreshExecutions < 1 || contract.FreshExecutions > fresh {
				return inputs, fmt.Errorf("frozen profile %s declares invalid fresh executions", profileName)
			}
			contractFresh = contract.FreshExecutions
		}
		perCell := contract.MeasuredSamples * contract.Processes * contractFresh
		for _, workload := range workloads.Profiles[profileName].Workloads {
			for _, scale := range workload.Scales {
				for _, mode := range workload.Modes {
					cell := strings.Join([]string{experimentID, workload.ID, scale, mode}, "/")
					if protocolCells[cell] {
						return inputs, fmt.Errorf("frozen protocol declares cell %s twice", cell)
					}
					protocolCells[cell] = true
					cellSamples[cell] = perCell
					entry.Cells = append(entry.Cells, cell)
					entry.MeasuredSamples += perCell
					segment, free := segmentFor(profileName, workload.ID)
					if free {
						key := segmentKey{segment.id, segment.experiment, segment.protocolProfile}
						segmentCells[key] = append(segmentCells[key], cell)
						nonProfile[cell] = true
						required = append(required, cell)
						entry.NonProfileCells++
					} else {
						if contractFresh != fresh {
							return inputs, fmt.Errorf("frozen profile %s overrides fresh executions for a profile-deployment cell", profileName)
						}
						entry.ProfileCells++
					}
				}
			}
		}
		shape.Experiments = append(shape.Experiments, entry)
	}
	if len(protocol.Campaign.Contracts) == 0 || len(contractByProfile) != len(workloads.Profiles) {
		return inputs, errors.New("frozen workload profiles and replicate-contract profiles differ")
	}
	finalizerExperiments := map[string]bool{}
	for _, experiment := range protocol.Campaign.FinalizerExperiments {
		finalizerExperiments[experiment] = true
	}
	if len(finalizerExperiments) != len(protocolExperiments) {
		return inputs, errors.New("campaign_finalizer_requires_experiments differs from the frozen workload profiles")
	}
	for experiment := range protocolExperiments {
		if !finalizerExperiments[experiment] {
			return inputs, fmt.Errorf("campaign_finalizer_requires_experiments omits %s", experiment)
		}
	}

	var campaigns []PlannedNonProfileCampaign
	for key, cells := range segmentCells {
		contract := contractByProfile[key.profile]
		segmentFresh := fresh
		if contract.FreshExecutions > 0 {
			segmentFresh = contract.FreshExecutions
		}
		sort.Strings(cells)
		campaigns = append(campaigns, PlannedNonProfileCampaign{
			ID: key.id, ExperimentID: key.experiment, ProtocolProfile: key.profile,
			ExecutionModel: "deployment_free_process", FreshExecutions: segmentFresh,
			ProcessReplicates: contract.Processes, WarmupsPerCell: contract.Warmups,
			MeasuredSamplesPerCell: contract.MeasuredSamples, StateInheritance: false,
			ProfileBinding: "forbidden", Cells: cells,
		})
	}
	sort.Slice(campaigns, func(i, j int) bool { return campaigns[i].ID < campaigns[j].ID })
	for _, campaign := range campaigns {
		segment := ShapeSegment{
			ID: campaign.ID, ExperimentID: campaign.ExperimentID, ProtocolProfile: campaign.ProtocolProfile,
			Cells: len(campaign.Cells), ProcessReplicates: campaign.ProcessReplicates,
			WarmupsPerCell: campaign.WarmupsPerCell, MeasuredSamplesPerCell: campaign.MeasuredSamplesPerCell,
		}
		if campaign.FreshExecutions != fresh {
			segment.FreshExecutions = campaign.FreshExecutions
		}
		for _, cell := range campaign.Cells {
			segment.MeasuredSamples += cellSamples[cell]
		}
		shape.DeploymentFreeSegments = append(shape.DeploymentFreeSegments, segment)
		shape.NonProfileCells += segment.Cells
		shape.NonProfileCellsByExperiment[segment.ExperimentID] += segment.Cells
		shape.NonProfileMeasuredSamples += segment.MeasuredSamples
	}
	for _, segment := range shape.DeploymentFreeSegments {
		shape.DeploymentFreeExecutions += segment.Executions(fresh)
	}

	filtered, pilotOnly, err := scopeRegistryToProtocol(registry, protocolCells, nonProfile, rq5Map)
	if err != nil {
		return inputs, err
	}
	covered := map[string]string{}
	for _, profile := range filtered.Profiles {
		deployment := ShapeDeployment{Alias: profile.Alias, Experiments: append([]string(nil), profile.Experiments...),
			PilotOnlyCells: pilotOnly[profile.Alias]}
		for _, cell := range profile.Cells {
			if nonProfile[cell] {
				continue
			}
			protocolCell, err := protocolCoordinate(cell, rq5Map)
			if err != nil {
				return inputs, err
			}
			if owner, taken := covered[protocolCell]; taken {
				return inputs, fmt.Errorf("protocol cell %s is carried by both %s and %s", protocolCell, owner, profile.Alias)
			}
			covered[protocolCell] = profile.Alias
			deployment.Cells++
			deployment.MeasuredSamples += cellSamples[protocolCell]
			required = append(required, cell)
		}
		if deployment.Cells == 0 {
			continue
		}
		sort.Strings(deployment.Experiments)
		shape.Deployments = append(shape.Deployments, deployment)
		shape.ProfileCells += deployment.Cells
		shape.ProfileMeasuredSamples += deployment.MeasuredSamples
	}
	sort.Slice(shape.Deployments, func(i, j int) bool { return shape.Deployments[i].Alias < shape.Deployments[j].Alias })
	var uncovered []string
	for cell := range protocolCells {
		if !nonProfile[cell] && covered[cell] == "" {
			uncovered = append(uncovered, cell)
		}
	}
	if len(uncovered) != 0 {
		sort.Strings(uncovered)
		return inputs, fmt.Errorf("%d frozen protocol cells are carried by no registered profile, for example %v",
			len(uncovered), uncovered[:min(5, len(uncovered))])
	}
	shape.ProfileDeployments = len(shape.Deployments)
	shape.DeploymentRecords = shape.ProfileDeployments * fresh
	shape.TotalCells = shape.ProfileCells + shape.NonProfileCells
	shape.MeasuredSamples = shape.ProfileMeasuredSamples + shape.NonProfileMeasuredSamples
	if shape.TotalCells != len(protocolCells) || len(required) != shape.TotalCells {
		return inputs, fmt.Errorf("publication denominator is %d cells, the frozen protocol declares %d",
			len(required), len(protocolCells))
	}
	sort.Strings(required)
	inputs = PublicationInputs{
		Shape: shape, Registry: filtered, Required: required, NonProfile: nonProfile,
		NonProfileCampaigns: campaigns, ProtocolExperiments: protocolExperiments,
	}
	return inputs, nil
}

func segmentFor(protocolProfile, workload string) (deploymentFreeSegment, bool) {
	for _, segment := range deploymentFreeSegments {
		if segment.protocolProfile == protocolProfile && (segment.workload == "" || segment.workload == workload) {
			return segment, true
		}
	}
	return deploymentFreeSegment{}, false
}

// protocolCoordinate maps a registry (campaign) cell to its frozen protocol
// cell. Only RQ5 uses distinct campaign coordinates, through the
// source-controlled coordinate map.
func protocolCoordinate(cell string, rq5Map RQ5WorkloadCellMap) (string, error) {
	if !strings.HasPrefix(cell, "rq5/") {
		return cell, nil
	}
	translated, err := rq5Map.TranslateCampaignCells([]string{cell})
	if err != nil || len(translated) != 1 {
		return "", fmt.Errorf("RQ5 campaign cell %s has no protocol coordinate", cell)
	}
	return translated[0], nil
}

// scopeRegistryToProtocol keeps the profiles that carry frozen protocol cells
// and, within each, only those cells and their experiments. A profile carrying
// only extension cells (a registered pilot profile, for example the
// refused-footprint ladder or the counter release arm) is pilot-runnable but
// never part of the publication denominator until the protocol admits its
// cells. A profile carrying both (the benign-x4 closure also carries the
// throughput experiment) deploys for its protocol cells only; its extension
// cells are counted per alias and stay pilot-only. An experiment is never
// split: when the protocol admits one of its cells on a profile, every cell
// of that experiment on that profile must be a protocol cell.
func scopeRegistryToProtocol(registry Registry, protocolCells, nonProfile map[string]bool,
	rq5Map RQ5WorkloadCellMap) (Registry, map[string]int, error) {
	filtered := registry
	filtered.Profiles = nil
	pilotOnly := map[string]int{}
	for _, profile := range registry.Profiles {
		var cells []string
		inside := map[string]bool{}
		outside := map[string]bool{}
		for _, cell := range profile.Cells {
			experiment := strings.SplitN(cell, "/", 2)[0]
			protocolCell, err := protocolCoordinate(cell, rq5Map)
			if err == nil && (protocolCells[protocolCell] || nonProfile[cell]) {
				cells = append(cells, cell)
				inside[experiment] = true
			} else {
				outside[experiment] = true
			}
		}
		for experiment := range inside {
			if outside[experiment] {
				return Registry{}, nil, fmt.Errorf("profile %q carries experiment %s both inside and outside the frozen protocol",
					profile.Alias, experiment)
			}
		}
		if len(cells) == 0 {
			continue
		}
		scoped := profile
		scoped.Cells = cells
		scoped.Experiments = nil
		for _, experiment := range profile.Experiments {
			if inside[experiment] {
				scoped.Experiments = append(scoped.Experiments, experiment)
			}
		}
		if len(scoped.Experiments) != len(inside) {
			return Registry{}, nil, fmt.Errorf("profile %q experiments do not match its cells", profile.Alias)
		}
		pilotOnly[profile.Alias] = len(profile.Cells) - len(cells)
		filtered.Profiles = append(filtered.Profiles, scoped)
	}
	return filtered, pilotOnly, nil
}

func sha256Hex(payload []byte) string {
	digest := sha256.Sum256(payload)
	return hex.EncodeToString(digest[:])
}
