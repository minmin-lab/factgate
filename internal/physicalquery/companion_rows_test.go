package physicalquery

import "testing"

// Per-row accounting derives the companion's evidence rows from the influence
// limit; a per-block product replaces that with its own allowance, and only
// under expanded evidence.
func TestDeriveLimitsCompanionRowAllowance(t *testing.T) {
	state := LedgerPreState{RemainingRows: 5000, InfluenceFacts: 4320, UsesExpandedEvidence: true, HasExposureContext: true}
	perRow, err := DeriveLimits(state, 100)
	if err != nil {
		t.Fatal(err)
	}
	if perRow.CompanionEvidenceRows != 4320 || perRow.CompanionPolicyRows != 4321 {
		t.Fatalf("per-row limits = %+v", perRow)
	}

	state.CompanionRows = 1_000_000
	perBlock, err := DeriveLimits(state, 100)
	if err != nil {
		t.Fatal(err)
	}
	if perBlock.CompanionEvidenceRows != 1_000_000 || perBlock.CompanionPolicyRows != 1_000_001 {
		t.Fatalf("per-block limits = %+v", perBlock)
	}
	if perBlock.VisibleRowLimit != perRow.VisibleRowLimit {
		t.Fatalf("the allowance changed the visible limit: %d -> %d", perRow.VisibleRowLimit, perBlock.VisibleRowLimit)
	}

	// Without expanded evidence the companion follows the visible limit and
	// the allowance is not consulted.
	state.UsesExpandedEvidence = false
	plain, err := DeriveLimits(state, 100)
	if err != nil {
		t.Fatal(err)
	}
	if plain.CompanionEvidenceRows != 100 || plain.CompanionPolicyRows != 100 {
		t.Fatalf("non-expanded limits = %+v", plain)
	}
}
