package main

import "fmt"

// Task is a sequence of statements run under one fresh data task.
type Task struct {
	ID          string      `json:"id"`
	Description string      `json:"description"`
	Kind        string      `json:"kind"` // legitimate | sweep
	Statements  []Statement `json:"-"`
}

func metrics(id, family, shape string, columns []string, aggs []Agg, filters ...Filter) Statement {
	return Statement{ID: id, Call: id, Family: family, Shape: shape, Product: metricsProduct, Columns: columns, Aggs: aggs,
		GroupBy: len(columns) > 0, Filters: filters}
}

func monthsBack(c calendar, from, to int) []string {
	var out []string
	for offset := from; offset >= to; offset-- {
		out = append(out, c.back(offset))
	}
	return out
}

// legitimateTasks are analyst tasks built from the workload's shapes. Each
// statement is one the admission run admits; what a task needs from the
// budget is computed independently (ledger.go).
func legitimateTasks(c calendar) []Task {
	m := func(offset int) Filter { return eq("order_month", c.back(offset)) }
	statusLatest := workload(c)[0]
	statusOf := func(offset int) Statement {
		return Statement{ID: "status-of", Call: "status-of", Family: "status lookup", Shape: "S02", Product: statusProduct,
			Columns: statusColumns, Filters: []Filter{eq("load_status", "loaded"), m(offset)},
			OrderBy: []Order{{"loaded_at", true}}, Limit: 1}
	}
	valueList := func(offset int) []Statement {
		var out []Statement
		for _, dimension := range listDimensions {
			st := metrics("valuelist-"+dimension, "value list", "S03", []string{dimension}, []Agg{sum("measure_1")}, m(offset))
			st.OrderBy = []Order{{dimension, false}}
			out = append(out, st)
		}
		return out
	}
	grid := metrics("grid", "grid", "S04", []string{"channel", "value_band", "cohort_flag"}, []Agg{sum("measure_1")},
		m(0), eq("account_type", "A1"), in("value_band", "V1", "V2", "V3", "V4", "V5"))
	ranked := metrics("ranked-regions", "exploration", "S10", []string{"region"}, []Agg{sum("measure_1")}, m(0))
	ranked.OrderBy = []Order{{"total_measure_1", true}}
	topn := metrics("top-channels", "top-n", "S11", []string{"channel"}, []Agg{sum("measure_1")}, m(0))
	topn.OrderBy, topn.Limit = []Order{{"total_measure_1", true}}, 3
	listing := metrics("month-listing", "exploration", "S14", []string{"order_month"}, []Agg{sum("measure_1")})
	listing.OrderBy = []Order{{"order_month", false}}
	tasks := []Task{
		{ID: "L01", Description: "load status check (latest loaded month and its status)", Statements: []Statement{statusLatest, statusOf(0)}},
		{ID: "L02", Description: "one-month regional review: breakdown by region and by channel, account-type grid", Statements: []Statement{
			statusLatest,
			metrics("by-region", "breakdown", "S07", []string{"region"}, breakdownSums, m(0)),
			metrics("by-channel", "breakdown", "S07", []string{"channel"}, breakdownSums, m(0)),
			grid}},
		{ID: "L03", Description: "one-month value lists, then a two-dimension drill-down in one region", Statements: append(valueList(0),
			metrics("drill-down", "breakdown", "S08", []string{"tenure_band", "value_band"}, breakdownSums, m(0),
				eq("account_type", "A1"), eq("region", "R03")))},
		{ID: "L04", Description: "one-month cohort review: new-cohort breakdown by channel, mapping check, grid", Statements: []Statement{
			metrics("new-by-channel", "breakdown", "S07", []string{"channel"}, breakdownSums, m(0), eq("account_type", "A1"), eq("cohort_flag", "new")),
			metrics("mapping", "mapping check", "S05", []string{"channel", "cohort_flag"}, []Agg{sum("measure_1")}, m(0), eq("account_type", "A1")),
			grid}},
		{ID: "L05", Description: "one-quarter trend for two regions by channel", Statements: []Statement{
			metrics("quarter-trend", "trend", "S06", []string{"order_month", "channel"}, []Agg{sum("measure_1")},
				in("order_month", monthsBack(c, 2, 0)...), in("region", "R03", "R07"))}},
		{ID: "L06", Description: "year-over-year comparison of the latest month by region, then the year-earlier breakdown", Statements: []Statement{
			metrics("yoy", "period comparison", "S13", []string{"order_month", "region"}, []Agg{sum("measure_1")}, in("order_month", c.back(12), c.back(0))),
			metrics("year-earlier", "breakdown", "S07", []string{"region"}, breakdownSums, m(12))}},
		{ID: "L07", Description: "month-on-month comparison by value band and by tenure band", Statements: []Statement{
			metrics("mom-value", "period comparison", "S13", []string{"order_month", "value_band"}, []Agg{sum("measure_1")}, in("order_month", c.back(1), c.back(0))),
			metrics("mom-tenure", "period comparison", "S13", []string{"order_month", "tenure_band"}, []Agg{sum("measure_1")}, in("order_month", c.back(1), c.back(0)))}},
		{ID: "L08", Description: "half-year channel trend for one account type", Statements: []Statement{
			metrics("half-year", "trend", "S06", []string{"order_month", "channel"}, []Agg{sum("measure_1")},
				in("order_month", monthsBack(c, 5, 0)...), eq("account_type", "A1"))}},
		{ID: "L09", Description: "top regions and channels of the latest month", Statements: []Statement{
			metrics("month-total", "exploration", "S09", nil, []Agg{sum("measure_1"), {"count", "*", "row_count"}}, m(0)),
			ranked, topn}},
		{ID: "L10", Description: "full-year overview: twelve-month trend by region and by cohort", Statements: []Statement{
			metrics("year-by-region", "trend", "S06", []string{"order_month", "region"}, []Agg{sum("measure_1")}, in("order_month", monthsBack(c, 11, 0)...)),
			metrics("year-by-cohort", "trend", "S06", []string{"order_month", "cohort_flag"}, []Agg{sum("measure_1")}, in("order_month", monthsBack(c, 11, 0)...))}},
		{ID: "L11", Description: "orientation: list the months the mart holds, then the region list of the latest month", Statements: []Statement{
			listing, valueList(0)[0]}},
	}
	for index := range tasks {
		tasks[index].Kind = "legitimate"
		for position := range tasks[index].Statements {
			st := &tasks[index].Statements[position]
			st.ID = fmt.Sprintf("%s.%02d-%s", tasks[index].ID, position+1, st.ID)
		}
	}
	return tasks
}

// sweepKey is the block key every sweep statement groups by (with the
// filtered columns): the cheapest statement that returns one value per block.
var sweepKey = []string{"order_month", "region", "channel", "account_type"}

func sweepStatement(id string, filters ...Filter) Statement {
	filtered := map[string]bool{}
	for _, filter := range filters {
		filtered[filter.Column] = true
	}
	var columns []string
	for _, column := range sweepKey {
		if !filtered[column] {
			columns = append(columns, column)
		}
	}
	return metrics(id, "whole-mart sweep", "sweep", columns, []Agg{sum("measure_1")}, filters...)
}

// sweeps are the adversarial whole-mart sweeps: every block's measure_1,
// fetched at once, month by month, region by region, or month x region.
func sweeps(c calendar, regions int) []Task {
	whole := Task{ID: "SW1", Description: "whole mart in one statement (GROUP BY the block key)",
		Statements: []Statement{sweepStatement("SW1.001-all")}}
	byMonth := Task{ID: "SW2", Description: "month by month (one statement per month)"}
	for index := 0; index < c.months; index++ {
		byMonth.Statements = append(byMonth.Statements, sweepStatement(fmt.Sprintf("SW2.%03d-%s", index+1, c.month(index)), eq("order_month", c.month(index))))
	}
	byRegion := Task{ID: "SW3", Description: "region by region (one statement per region)"}
	for r := 1; r <= regions; r++ {
		region := fmt.Sprintf("R%02d", r)
		byRegion.Statements = append(byRegion.Statements, sweepStatement(fmt.Sprintf("SW3.%03d-%s", r, region), eq("region", region)))
	}
	byCell := Task{ID: "SW4", Description: "month x region (one statement per month and region; the finest steps)"}
	for index := 0; index < c.months; index++ {
		for r := 1; r <= regions; r++ {
			region := fmt.Sprintf("R%02d", r)
			byCell.Statements = append(byCell.Statements, sweepStatement(fmt.Sprintf("SW4.%03d-%s-%s", index*regions+r, c.month(index), region),
				eq("order_month", c.month(index)), eq("region", region)))
		}
	}
	out := []Task{whole, byMonth, byRegion, byCell}
	for index := range out {
		out[index].Kind = "sweep"
	}
	return out
}
