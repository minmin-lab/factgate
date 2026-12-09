package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// printTables prints, per record: the admission table per shape, each
// refusal, and the budget curve.
func printTables(directory string) error {
	paths, err := filepath.Glob(filepath.Join(directory, "e5-*.json"))
	if err != nil {
		return err
	}
	sort.Strings(paths)
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var rec record
		if err := json.Unmarshal(raw, &rec); err != nil || rec.Schema != recordSchema {
			continue
		}
		fmt.Printf("## %s (%s, %s units, %d mart facts)\n\n", rec.ArmID, rec.Outcome.Status, fmt.Sprint(rec.MetricsUnits), rec.MartFacts)
		if len(rec.Admission.Statements) > 0 {
			printAdmission(rec)
		}
		if len(rec.Budget) > 0 {
			printBudget(rec)
		}
	}
	return nil
}

func printAdmission(rec record) {
	type tally struct {
		family                                       string
		statements, admitted, compared, equal, depOK int
		calls                                        map[string]bool
	}
	shapes := map[string]*tally{}
	var order []string
	for _, st := range rec.Admission.Statements {
		t := shapes[st.Shape]
		if t == nil {
			t = &tally{family: st.Family, calls: map[string]bool{}}
			shapes[st.Shape] = t
			order = append(order, st.Shape)
		}
		t.statements++
		t.calls[st.Call] = true
		if st.Admitted {
			t.admitted++
		}
		if st.RowsEqual != nil {
			t.compared++
			if *st.RowsEqual {
				t.equal++
			}
		}
		if st.DependencyMatches != nil && *st.DependencyMatches {
			t.depOK++
		}
	}
	fmt.Println("| shape | family | tool calls | statements | admitted | rows = direct SQL | Dependency = SQL count |")
	fmt.Println("|---|---|---|---|---|---|---|")
	var total tally
	for _, shape := range order {
		t := shapes[shape]
		fmt.Printf("| %s | %s | %d | %d | %d | %d/%d | %d/%d |\n", shape, t.family, len(t.calls), t.statements, t.admitted,
			t.equal, t.compared, t.depOK, t.admitted)
		if !strings.HasPrefix(shape, "N") {
			total.statements += t.statements
			total.admitted += t.admitted
			total.compared += t.compared
			total.equal += t.equal
			total.depOK += t.depOK
		}
	}
	fmt.Printf("| application shapes | | | %d | %d | %d/%d | %d/%d |\n\n", total.statements, total.admitted, total.equal,
		total.compared, total.depOK, total.admitted)
	fmt.Println("| statement | shape | admitted | refusal | code | message | charged R/D/O | expected D |")
	fmt.Println("|---|---|---|---|---|---|---|---|")
	for _, st := range rec.Admission.Statements {
		fmt.Printf("| %s | %s | %v | %s | %s | %s | %d/%d/%d | %d |\n", st.ID, st.Shape, st.Admitted, st.RefusalClass, st.ErrorCode,
			strings.ReplaceAll(truncate(st.ErrorMessage, 120), "|", "/"), st.Charged.Release, st.Charged.Dependency, st.Charged.Outcome,
			st.ExpectedDependency)
	}
	fmt.Println()
}

func printBudget(rec record) {
	fmt.Println("| regime | fraction | limits R/D/O | legitimate completed | SW1 at refusal | SW2 at refusal | SW3 at refusal | SW4 at refusal | SW4 at end | checks |")
	fmt.Println("|---|---|---|---|---|---|---|---|---|---|")
	for _, point := range rec.Budget {
		sweep := map[string]*taskRecord{}
		checks := true
		var done []string
		for _, task := range point.Tasks {
			if task.Kind == "sweep" {
				sweep[task.ID] = task
			} else if task.Completed {
				done = append(done, task.ID)
			}
			checks = checks && task.ChargesMatch && task.RefusalsLeaveLedger && (point.Regime != "dependency" || task.PredictionsMatch)
		}
		cell := func(id string, end bool) string {
			task := sweep[id]
			if task == nil {
				return "-"
			}
			if end {
				return fmt.Sprintf("%d (%.1f%%)", task.UnitsAtEnd, 100*task.CoverageAtEnd)
			}
			return fmt.Sprintf("%d (%.1f%%)", task.UnitsAtFirstRefusal, 100*task.CoverageAtRefusal)
		}
		fmt.Printf("| %s | %.2f | %d/%d/%d | %d/%d (%s) | %s | %s | %s | %s | %s | %v |\n", point.Regime, point.Fraction,
			point.Limits.Release, point.Limits.Dependency, point.Limits.Outcome, point.Legitimate, point.LegitTotal,
			strings.Join(done, " "), cell("SW1", false), cell("SW2", false), cell("SW3", false), cell("SW4", false), cell("SW4", true), checks)
	}
	fmt.Println()
	if len(rec.Budget) > 0 {
		fmt.Println("| task | description | need Dependency | need blocks | statements |")
		fmt.Println("|---|---|---|---|---|")
		for _, task := range rec.Budget[0].Tasks {
			fmt.Printf("| %s | %s | %d | %d | %d |\n", task.ID, task.Description, task.NeedDependency, task.NeedUnits, task.Statements)
		}
		fmt.Println()
	}
}

func truncate(text string, limit int) string {
	if runes := []rune(text); len(runes) > limit {
		return string(runes[:limit]) + "..."
	}
	return text
}
