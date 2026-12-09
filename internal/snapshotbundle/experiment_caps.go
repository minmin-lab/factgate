package snapshotbundle

import (
	"fmt"
	"regexp"
	"strings"
)

// Experiment-only size-cap lift.
//
// The per-dictionary (HOT) and per-bundle publication ceilings below, and the
// Gateway's per-process HOT ceiling, are production limits. The declared-grain
// experiment (E1) has to report what row-grain accounting really costs at
// sizes beyond them, so the offline tools and the Gateway process accept one
// explicit switch that lifts them. Nothing else can: the switch is read only
// from the process environment of snapshot-index, snapshot-sidecar-install and
// the Gateway, never from a Catalog, a compiler input, a task or a request.
//
// Fail-closed rule (ExperimentCapLiftFromEnv):
//   - unset or empty: caps unchanged (the default path does not consult
//     anything else, so default behaviour is byte-identical);
//   - the value must be an experiment identifier, not a boolean;
//   - TASKGATE_EXPERIMENT_CLASS must be "pilot", or "publication" with the
//     experiment listed in capLiftPublicationExperiments. Any other class --
//     including an ordinary deployment, which has no class -- is refused, so
//     the tool or Gateway exits instead of running with lifted caps.
//
// capLiftPublicationExperiments is the explicit declaration a sealed
// experiment needs. It is empty: no experiment of the current protocol
// declares lifted caps, so a publication-class run with the switch is refused.
// Adding an entry is a reviewed source change, made together with the
// protocol that declares the experiment.
const (
	ExperimentCapLiftEnv  = "TASKGATE_EXPERIMENT_LIFT_SIZE_CAPS"
	ExperimentClassEnv    = "TASKGATE_EXPERIMENT_CLASS"
	ExperimentLiftedBytes = int64(1 << 40)
)

var (
	capLiftPublicationExperiments = map[string]bool{"grain": true}
	experimentIDPattern           = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)
)

// ExperimentCapLift is the parsed switch. The zero value means caps are in force.
type ExperimentCapLift struct {
	Enabled    bool
	Experiment string
	Class      string
}

// ExperimentCapLiftFromEnv parses the switch from getenv (os.Getenv in the
// commands). A non-nil error means the process must refuse to run.
func ExperimentCapLiftFromEnv(getenv func(string) string) (ExperimentCapLift, error) {
	experiment := strings.TrimSpace(getenv(ExperimentCapLiftEnv))
	if experiment == "" {
		return ExperimentCapLift{}, nil
	}
	if !experimentIDPattern.MatchString(experiment) {
		return ExperimentCapLift{}, fmt.Errorf("%s must name the experiment that lifts the size caps", ExperimentCapLiftEnv)
	}
	class := strings.TrimSpace(getenv(ExperimentClassEnv))
	switch class {
	case "pilot":
	case "publication":
		if !capLiftPublicationExperiments[experiment] {
			return ExperimentCapLift{}, fmt.Errorf(
				"%s=%s refused in a publication-class run: experiment %q does not declare lifted size caps",
				ExperimentCapLiftEnv, experiment, experiment)
		}
	default:
		return ExperimentCapLift{}, fmt.Errorf("%s is only accepted with %s=pilot (or a declaring publication experiment); got %q",
			ExperimentCapLiftEnv, ExperimentClassEnv, class)
	}
	return ExperimentCapLift{Enabled: true, Experiment: experiment, Class: class}, nil
}

// Banner is the line the commands print when the caps are lifted.
func (lift ExperimentCapLift) Banner() string {
	if !lift.Enabled {
		return ""
	}
	return fmt.Sprintf("EXPERIMENT-ONLY: snapshot size caps LIFTED (experiment=%s class=%s; per-dictionary %d -> %d bytes, per-bundle %d -> %d bytes); not a production configuration",
		lift.Experiment, lift.Class, maxHotPublishedBytes, ExperimentLiftedBytes, maxPublishedBytes, ExperimentLiftedBytes)
}

// PublicationLimits returns the limits the switch selects: the production
// defaults when disabled, the lifted ceilings when enabled.
func (lift ExperimentCapLift) PublicationLimits() PublicationLimits {
	if !lift.Enabled {
		return DefaultPublicationLimits()
	}
	return PublicationLimits{MaxBytes: ExperimentLiftedBytes, MaxHotBytes: ExperimentLiftedBytes, capsLifted: true}
}

// CapsLifted reports whether these limits came from the experiment switch.
func (limits PublicationLimits) CapsLifted() bool { return limits.capsLifted }

// ceilings are the largest MaxBytes / MaxHotBytes these limits may carry.
func (limits PublicationLimits) ceilings() (uint64, uint64) {
	if limits.capsLifted {
		return uint64(ExperimentLiftedBytes), uint64(ExperimentLiftedBytes)
	}
	return maxPublishedBytes, maxHotPublishedBytes
}
