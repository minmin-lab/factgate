package querybinding

import (
	"encoding/json"
	"strings"
	"testing"
)

// The companion row allowance is absent for per-row accounting, so a pre-state
// signed before the member existed keeps its bytes and its digest.
func TestExposureLedgerBeforeWithoutAllowanceIsUnchanged(t *testing.T) {
	ledger := testLedger(t)
	encoded, err := json.Marshal(ledger)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "companion_rows") {
		t.Fatalf("a zero allowance is encoded: %s", encoded)
	}
	plain := ledger
	plain.CompanionRows = 0
	resealed, err := plain.Seal()
	if err != nil {
		t.Fatal(err)
	}
	if resealed.SHA256 != ledger.SHA256 {
		t.Fatalf("digest changed without an allowance: %s -> %s", ledger.SHA256, resealed.SHA256)
	}
}

func TestExposureLedgerBeforeAllowanceIsSignedAndBounded(t *testing.T) {
	ledger := testLedger(t)
	withAllowance := ledger
	withAllowance.CompanionRows = 1_000_000
	sealed, err := withAllowance.Seal()
	if err != nil {
		t.Fatal(err)
	}
	if sealed.SHA256 == ledger.SHA256 {
		t.Fatal("the allowance is not covered by the digest")
	}
	// Changing it after sealing is detected.
	tampered := sealed
	tampered.CompanionRows = 2_000_000
	if err := tampered.Validate(); err == nil {
		t.Fatal("a changed allowance still validates")
	}
	// It means something under expanded evidence only.
	notExpanded := ledger
	notExpanded.UsesExpandedEvidence = false
	notExpanded.CompanionRows = 10
	if _, err := notExpanded.Seal(); err == nil {
		t.Fatal("an allowance without expanded evidence was sealed")
	}
	negative := ledger
	negative.CompanionRows = -1
	if _, err := negative.Seal(); err == nil {
		t.Fatal("a negative allowance was sealed")
	}
}
