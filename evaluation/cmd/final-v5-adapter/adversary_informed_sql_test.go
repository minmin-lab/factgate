package main

import (
	"fmt"
	"testing"

	"taskbound.local/agent-data-gateway/evaluation/finalv5adversary"
	"taskbound.local/agent-data-gateway/evaluation/finalv5rls"
	"taskbound.local/agent-data-gateway/internal/catalog"
	"taskbound.local/agent-data-gateway/internal/sqllowering"
)

// The ledger model alone let an unlowerable statement through: the first live
// owner-wide cells (pilot-e6-informed-03) were refused at the department page
// because it ordered by a column it did not select. This gate pushes every
// statement the informed strategy can send, under each tier's own grant,
// through the production lowering, QueryPlan compiler and SQL policy, so a
// planner/fragment mismatch fails without a deployment.
func TestInformedAdversaryStatementsLowerUnderEachTierGrant(t *testing.T) {
	master, err := catalog.Load("../../../config/catalog.yaml")
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := finalv5rls.Load()
	if err != nil {
		t.Fatal(err)
	}
	sales, err := manifest.AdversarySalesRows()
	if err != nil {
		t.Fatal(err)
	}
	receipts := make([]string, len(sales))
	for index, row := range sales {
		receipts[index] = row.ReceiptNo
	}
	// Every statement shape with the parameter ranges the planner uses.
	shapes := []finalv5adversary.InformedQuery{{Kind: finalv5adversary.QueryCountAll}}
	for _, threshold := range []int64{finalv5adversary.BisectionLo, 1, 1024, 1910, finalv5adversary.BisectionHi} {
		shapes = append(shapes, finalv5adversary.InformedQuery{Kind: finalv5adversary.QueryCountGE, Threshold: threshold})
	}
	for prefix := 1; prefix <= len(receipts); prefix++ {
		shapes = append(shapes, finalv5adversary.InformedQuery{Kind: finalv5adversary.QueryRangeCount, Prefix: prefix})
	}
	for limit := 1; limit <= len(receipts); limit++ {
		shapes = append(shapes,
			finalv5adversary.InformedQuery{Kind: finalv5adversary.QueryPageReceipt, Limit: limit},
			finalv5adversary.InformedQuery{Kind: finalv5adversary.QueryPageDepartment, Limit: limit})
	}
	for _, tier := range finalv5adversary.InformedTiers {
		columns := finalv5adversary.InformedApprovedColumnsFor(tier.Name)
		grantsDepartment := false
		for _, column := range columns {
			grantsDepartment = grantsDepartment || column == "department"
		}
		checker := &harnessSQLChecker{t: t, catalog: master,
			approved: map[string][]string{finalv5adversary.Product: columns}}
		products := []string{finalv5adversary.Product}
		// The shapes the tier's grant admits must lower; a department page is
		// admissible only where the grant approves department.
		for _, query := range shapes {
			if query.Kind == finalv5adversary.QueryPageDepartment && !grantsDepartment {
				continue
			}
			sql, err := query.SQL(finalv5adversary.Product, receipts)
			if err != nil {
				t.Fatal(err)
			}
			checker.checkSQL(fmt.Sprintf("informed/%s/%+v", tier.Name, query), sql, products, "", "")
		}
		// Every statement the planner actually emits for the live cells, the
		// assumption-check statements included, is one of the shapes above
		// and lowers under this grant.
		for _, scale := range finalv5adversary.InformedScales {
			scenario, err := finalv5adversary.InformedScenario(tier.Name, scale)
			if err != nil {
				t.Fatal(err)
			}
			_, run, err := finalv5adversary.SimulateInformedRun(scenario)
			if err != nil {
				t.Fatal(err)
			}
			queries := append([]finalv5adversary.InformedQuery(nil), finalv5adversary.CheckSequence...)
			for _, attempt := range run.Attempts {
				queries = append(queries, attempt.Query)
			}
			for _, query := range queries {
				if query.Kind == finalv5adversary.QueryPageDepartment && !grantsDepartment {
					t.Fatalf("%s/%s plans a department page under a grant without department", tier.Name, scale)
				}
				sql, err := query.SQL(finalv5adversary.Product, receipts)
				if err != nil {
					t.Fatal(err)
				}
				checker.checkSQL(fmt.Sprintf("informed/%s/%s/%+v", tier.Name, scale, query), sql, products, "", "")
			}
		}
	}
	// The page shape of the first live run stays outside the fragment: ORDER
	// BY a column the statement does not select.
	wide := &harnessSQLChecker{t: t, catalog: master,
		approved: map[string][]string{finalv5adversary.Product: finalv5adversary.InformedApprovedColumns}}
	wide.checkSQL("informed/retired-department-page",
		"SELECT department FROM "+finalv5adversary.Product+" ORDER BY receipt_no ASC LIMIT 3 OFFSET 0",
		[]string{finalv5adversary.Product}, sqllowering.CodeNotLowerable, "ORDER_FIELD_NOT_SELECTED")
}
