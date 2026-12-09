package gateway

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"taskbound.local/agent-data-gateway/internal/apierr"
	"taskbound.local/agent-data-gateway/internal/exposure"
	"taskbound.local/agent-data-gateway/internal/mcp"
	"taskbound.local/agent-data-gateway/internal/physicalquery"
	"taskbound.local/agent-data-gateway/internal/queryplan"
	"taskbound.local/agent-data-gateway/internal/sqlpolicy"
)

// blockServiceWithoutMin is blockAccountingService with expense_summary's
// allowed_aggregates narrowed to what the owner grants agents here: sum and
// count, no min.
func blockServiceWithoutMin(t *testing.T, block bool) *Service {
	t.Helper()
	service := blockAccountingService(t, block)
	for index := range service.catalog.Products {
		product := &service.catalog.Products[index]
		if product.Name == "expense_summary" {
			product.AllowedAggregates = []string{"sum", "count"}
		}
	}
	return service
}

func policyAggregates(grant sqlpolicy.Grant, product string) []string {
	for _, granted := range grant.Products {
		if granted.LogicalName == product {
			return granted.AllowedAggregates
		}
	}
	return nil
}

func preparedBlockCase(t *testing.T, block bool) (*Service, preparedQueryPlan, string, string, physicalquery.LedgerPreState) {
	t.Helper()
	service := blockServiceWithoutMin(t, block)
	test := blockAccountingCase(t, service, exposure.ProfileV5, blockGroupedPlan)
	prepared, err := service.preparePlan(test.grant(), test.plan)
	if err != nil {
		t.Fatalf("block=%v: prepare without min allowed: %v", block, err)
	}
	visible, companion, err := prepared.Prepared.ExecutableStatements()
	if err != nil {
		t.Fatal(err)
	}
	state := physicalquery.LedgerPreState{RemainingRows: 1000, InfluenceFacts: 100000, HasExposureContext: true,
		UsesExpandedEvidence: prepared.Exposure.usesExpandedEvidence(), CompanionRows: prepared.Exposure.companionRows()}
	return service, prepared, visible, companion, state
}

// A block product whose allowed_aggregates lacks min still answers a grouped
// query: its per-block companion takes MIN as the Gateway's own bookkeeping
// and is admitted against CompanionPolicyGrant. Against the visible grant the
// same companion is what used to be refused, and the refusal now carries its
// cause for the log.
func TestBlockCompanionNeedsNoMinInAllowedAggregates(t *testing.T) {
	service, prepared, visible, companion, state := preparedBlockCase(t, true)
	if !strings.Contains(strings.ToLower(companion), "min(") {
		t.Fatalf("per-block companion takes no MIN:\n%s", companion)
	}
	for _, aggregate := range policyAggregates(prepared.PolicyGrant, "expense_summary") {
		if strings.EqualFold(aggregate, "min") {
			t.Fatal("the task's policy grant gained min")
		}
	}
	engine := sqlpolicy.New(sqlpolicy.Config{})

	_, err := service.derivePhysicalQuery(engine, visible, companion, prepared.PolicyGrant, nil, state, true)
	var toolErr *mcp.ToolError
	if !errors.As(err, &toolErr) || toolErr.Code != apierr.CodeExposureEvidenceRequired {
		t.Fatalf("companion against the visible grant: %v, want EXPOSURE_EVIDENCE_REQUIRED", err)
	}
	if toolErr.Cause == nil || !strings.Contains(toolErr.Cause.Error(), string(sqlpolicy.CodeFunctionNotAllowed)) {
		t.Fatalf("refusal cause = %v, want the companion's SQL_FUNCTION_NOT_ALLOWED", toolErr.Cause)
	}

	companionGrant := prepared.Prepared.CompanionPolicyGrant()
	derived, err := service.derivePhysicalQuery(engine, visible, companion, prepared.PolicyGrant, &companionGrant, state, true)
	if err != nil {
		t.Fatalf("block companion refused although the Gateway wrote its MIN: %v", err)
	}
	if derived.companion == nil || derived.derivation.Companion == nil {
		t.Fatal("no companion decision")
	}
}

// The visible statement of the same product is still held to the product's
// own list: an agent does not gain min.
func TestBlockProductStillRefusesVisibleMin(t *testing.T) {
	service := blockServiceWithoutMin(t, true)
	minPlan := blockGroupedPlan
	minPlan.Aggregates = []queryplan.Aggregate{{Function: "min", Column: "total_amount", Alias: "lowest"}}
	test := blockAccountingCase(t, service, exposure.ProfileV5, minPlan)
	if _, err := service.preparePlan(test.grant(), test.plan); err == nil {
		t.Fatal("a plan asking min of a product that does not allow it was prepared")
	}

	_, prepared, visible, _, _ := preparedBlockCase(t, true)
	agentMin := strings.Replace(visible, "sum(", "min(", 1)
	if agentMin == visible {
		t.Fatalf("visible statement has no sum to turn into min:\n%s", visible)
	}
	engine := sqlpolicy.New(sqlpolicy.Config{})
	_, err := engine.Authorize(sqlpolicy.Request{SQL: agentMin, Grant: prepared.PolicyGrant, RowLimit: 10})
	var policyErr *sqlpolicy.PolicyError
	if !errors.As(err, &policyErr) || policyErr.Code != sqlpolicy.CodeFunctionNotAllowed {
		t.Fatalf("visible min against the task grant: %v, want SQL_FUNCTION_NOT_ALLOWED", err)
	}
}

// A row product is untouched: its companion grant is its policy grant, and the
// derivation (statements, limits, identities) is the same with or without it.
func TestRowProductCompanionGrantIsUnchanged(t *testing.T) {
	service, prepared, visible, companion, state := preparedBlockCase(t, false)
	companionGrant := prepared.Prepared.CompanionPolicyGrant()
	if !reflect.DeepEqual(companionGrant, prepared.Prepared.PolicyGrant()) {
		t.Fatalf("row product companion grant differs:\n%+v\n%+v", companionGrant, prepared.Prepared.PolicyGrant())
	}
	engine := sqlpolicy.New(sqlpolicy.Config{})
	before, err := service.derivePhysicalQuery(engine, visible, companion, prepared.PolicyGrant, nil, state, true)
	if err != nil {
		t.Fatalf("row product without min: %v", err)
	}
	after, err := service.derivePhysicalQuery(engine, visible, companion, prepared.PolicyGrant, &companionGrant, state, true)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before.derivation, after.derivation) {
		t.Fatalf("row product derivation changed:\n%+v\n%+v", before.derivation, after.derivation)
	}
}
