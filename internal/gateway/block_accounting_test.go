package gateway

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"taskbound.local/agent-data-gateway/internal/apierr"
	"taskbound.local/agent-data-gateway/internal/catalog"
	"taskbound.local/agent-data-gateway/internal/exposure"
	"taskbound.local/agent-data-gateway/internal/mcp"
	"taskbound.local/agent-data-gateway/internal/physicalquery"
	"taskbound.local/agent-data-gateway/internal/queryplan"
)

// blockAccountingService is the repository Catalog with expense_summary
// declared per block, narrowed to the publications whose source rows are
// committed so the V5 ordinal path prepares without a database.
//
// Preparation resolves every publication the Catalog declares, so the
// narrowing drops the others together with the products bound to them. The
// struct is changed after loading: the Catalog digest the registry is keyed
// by stays the loaded one, which is all preparation compares.
func blockAccountingService(t *testing.T, block bool) *Service {
	t.Helper()
	loaded, err := catalog.Load(filepath.Join("..", "..", "config", "catalog.yaml"))
	if err != nil {
		t.Fatalf("load catalog: %v", err)
	}
	kept := map[string]bool{}
	var publications []catalog.SnapshotPublication
	for _, publication := range loaded.SnapshotPublications {
		if parityPublicationCarriesRows(t, publication.Name) {
			kept[publication.Name] = true
			publications = append(publications, publication)
		}
	}
	if !kept["expense-summary-v1"] {
		t.Fatal("fixture expects expense-summary-v1 to carry committed rows")
	}
	var products []catalog.Product
	for _, product := range loaded.Products {
		if !kept[product.SnapshotPublication] {
			continue
		}
		if product.Name == "expense_summary" && block {
			product.EntityKeyGranularity = catalog.EntityKeyBlock
		}
		products = append(products, product)
	}
	loaded.SnapshotPublications = publications
	loaded.Products = products
	return &Service{catalog: loaded, snapshotRegistry: buildParitySnapshotRegistry(t, loaded)}
}

func blockAccountingCase(t *testing.T, service *Service, profile string, plan queryplan.QueryPlan) parityCase {
	t.Helper()
	return resolveParityCase(t, service, parityCase{
		name: "block_accounting", profile: profile, products: []string{"expense_summary"},
		columns: map[string][]string{"expense_summary": summaryColumns}, plan: plan,
	})
}

func requireBlockRefusal(t *testing.T, err error, sentinel error, message string) {
	t.Helper()
	if !errors.Is(err, sentinel) {
		t.Fatalf("preparation error = %v, want %v", err, sentinel)
	}
	var toolErr *mcp.ToolError
	if !errors.As(err, &toolErr) || toolErr.Code != apierr.CodePolicyDenied {
		t.Fatalf("preparation error = %#v, want a POLICY_DENIED tool error", err)
	}
	if !strings.Contains(toolErr.Message, message) {
		t.Fatalf("tool message = %q, want it to contain %q", toolErr.Message, message)
	}
}

var blockGroupedPlan = queryplan.QueryPlan{Product: "expense_summary",
	Columns: []string{"month"}, GroupBy: []string{"month"},
	Aggregates: []queryplan.Aggregate{{Function: "sum", Column: "total_amount", Alias: "total"}}, Limit: 50}

// On the V5 ordinal path a detail-row plan is refused by CompileOrdinal, and
// the refusal reaches the agent as the specific message: the sentinel
// survives physicalquery.Prepare and the Gateway's mapping.
func TestBlockProductDetailRowsSurfaceTheGroupingMessage(t *testing.T) {
	service := blockAccountingService(t, true)
	detail := queryplan.QueryPlan{Product: "expense_summary", Columns: []string{"month", "total_amount"}, Limit: 50}
	test := blockAccountingCase(t, service, exposure.ProfileV5, detail)
	_, err := service.preparePlan(test.grant(), test.plan)
	requireBlockRefusal(t, err, queryplan.ErrBlockProductNeedsGrouping, "不返回明细行")
}

// The grouped plan prepares on V5, gets the per-(group, block) companion and
// the block allowance; the same plan on a row product gets neither.
func TestBlockProductGroupedPlanPreparesOnV5Only(t *testing.T) {
	for _, block := range []bool{true, false} {
		service := blockAccountingService(t, block)
		test := blockAccountingCase(t, service, exposure.ProfileV5, blockGroupedPlan)
		prepared, err := service.preparePlan(test.grant(), test.plan)
		if err != nil {
			t.Fatalf("block=%v: %v", block, err)
		}
		if prepared.Exposure == nil || prepared.Exposure.ordinal == nil {
			t.Fatalf("block=%v: no ordinal execution was prepared", block)
		}
		_, companion, err := prepared.Prepared.ExecutableStatements()
		if err != nil {
			t.Fatal(err)
		}
		want := int64(0)
		if block {
			want = blockCompanionRows
		}
		if got := prepared.Exposure.companionRows(); got != want {
			t.Fatalf("block=%v: companion row allowance = %d, want %d", block, got, want)
		}
		if grouped := strings.Contains(companion, "GROUP BY"); grouped != block {
			t.Fatalf("block=%v: companion grouped=%v:\n%s", block, grouped, companion)
		}
		// A per-block companion keeps rows whose key the publication does not
		// hold (left join); a per-row companion is unchanged (inner join).
		if left, inner := strings.Contains(companion, " LEFT JOIN "), strings.Contains(companion, " INNER JOIN "); left != block || inner == block {
			t.Fatalf("block=%v: companion joins left=%v inner=%v:\n%s", block, left, inner, companion)
		}
	}
}

// Every profile other than V5 -- including a plain task and V4, which also
// compiles an ordinal program -- refuses the product before anything is
// compiled, whatever the plan's shape.
func TestBlockProductIsRefusedOutsideV5(t *testing.T) {
	service := blockAccountingService(t, true)
	for _, profile := range []string{"", exposure.ProfileV1, exposure.ProfileV2, exposure.ProfileV3, exposure.ProfileV4} {
		t.Run("profile="+profile, func(t *testing.T) {
			test := blockAccountingCase(t, service, profile, blockGroupedPlan)
			_, err := service.preparePlan(test.grant(), test.plan)
			requireBlockRefusal(t, err, physicalquery.ErrBlockProductOutsideOrdinalV5, "taskgate-exposure-v5")
		})
	}
}

// A Join/Union names the product as one of several sources and is refused by
// name on V5 as well.
func TestBlockProductIsRefusedInRelationalPlans(t *testing.T) {
	service := blockAccountingService(t, true)
	test := blockAccountingCase(t, service, exposure.ProfileV5, branchFilteredUnionPlan())
	_, err := service.preparePlan(test.grant(), test.plan)
	requireBlockRefusal(t, err, physicalquery.ErrBlockProductOutsideOrdinalV5, "不能联接")
}

// A semantic View terminal is a source of a composed plan, so a block
// terminal is refused by PrepareSemanticView before compilation.
func TestBlockProductIsRefusedAsSemanticViewTerminal(t *testing.T) {
	parity := resolveSemanticViewCase(t, semanticViewCase{name: "projection", columns: []string{"amount"}, profile: exposure.ProfileV2})
	inputs := semanticViewInputsFor(t, parity)
	if _, err := physicalquery.PrepareSemanticView(inputs); err != nil {
		t.Fatalf("baseline preparation: %v", err)
	}
	mutateProduct(&inputs, parity.fixture.terminal.Name, func(product *catalog.Product) {
		product.EntityKeyGranularity = catalog.EntityKeyBlock
	})
	if _, err := physicalquery.PrepareSemanticView(inputs); !errors.Is(err, physicalquery.ErrBlockProductOutsideOrdinalV5) {
		t.Fatalf("PrepareSemanticView error = %v, want ErrBlockProductOutsideOrdinalV5", err)
	}
}
