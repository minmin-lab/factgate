package main

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Products of the E5 Catalog and the business relations they are frozen from.
const (
	metricsProduct = "mart_metrics"
	statusProduct  = "mart_status"
	metricsSource  = "mart.e5_mart_rows"
	statusSource   = "mart.e5_mart_status"
	scopeColumn    = "department"
	scopeValue     = "dept_a"
)

// Filter is one literal predicate: Op "=" with one value, or "IN".
type Filter struct {
	Column string   `json:"column"`
	Op     string   `json:"op"`
	Values []string `json:"values"`
}

// Agg is one aggregate in the select list; Column "*" only for count.
type Agg struct {
	Func, Column, Alias string
}

// Order is one ORDER BY item: a projected column or an aggregate alias.
type Order struct {
	Expr string
	Desc bool
}

// Statement is one SQL statement a tool sends, built from a structured spec
// the way the application's renderer builds it (single Product, projected
// group columns, aggregates, literal filters, optional ORDER BY / LIMIT).
type Statement struct {
	ID      string // e.g. "breakdown-3"
	Call    string // the tool call it belongs to, e.g. "breakdown-3"
	Family  string // generic tool family label
	Shape   string // shape id, see shapeNames
	Product string
	Columns []string
	Aggs    []Agg
	Filters []Filter // the scope predicate is added by SQL()
	GroupBy bool
	OrderBy []Order
	Limit   int
	// Raw replaces the rendered SQL (negative controls only); Negative marks
	// a deliberate out-of-policy probe that is not an application shape.
	Raw      string
	Negative bool
	// NoScope leaves out the scope predicate, as the application's renderer
	// does: the Gateway adds the task's mandatory scope itself.
	NoScope bool
}

// shapeNames describes each distinct shape (generic wording).
var shapeNames = map[string]string{
	"S01": "status lookup: row query on the status relation, = filter, ORDER BY 2 keys DESC, LIMIT 1",
	"S02": "status of one month: row query, 2 = filters, ORDER BY DESC, LIMIT 1",
	"S03": "value list: GROUP BY one dimension, sum, one month, ORDER BY the dimension",
	"S04": "grid: GROUP BY 3 dimensions (block + finer), sum, = month, = account_type, IN on a finer dimension",
	"S05": "mapping check: GROUP BY 2 dimensions, sum, = month, = account_type",
	"S06": "trend: GROUP BY month and one dimension, sum, IN list of months, optional = / IN filters",
	"S07": "breakdown, one dimension: GROUP BY 1, several sums, = month, optional = / IN filters",
	"S08": "breakdown, two dimensions: GROUP BY 2, several sums, = month, optional = / IN filters",
	"S09": "total: aggregates without GROUP BY (sum, count(*)), = month",
	"S10": "ranked breakdown: GROUP BY 1, ORDER BY the aggregate DESC",
	"S11": "top-N: GROUP BY 1, ORDER BY the aggregate DESC, LIMIT n",
	"S12": "filtered total: sum without GROUP BY, IN filter",
	"S13": "two-period comparison: GROUP BY month and one dimension, IN of two months",
	"S14": "month listing: GROUP BY month over the whole mart, ORDER BY month",
	"S15": "status grouped: GROUP BY 2 columns of the status relation, count(*)",
	"N1":  "negative control: a column the task does not grant",
	"N2":  "negative control: an aggregate the Catalog does not allow (avg)",
	"N3":  "negative control: a comparison filter on a measure (the application refuses it in its own tool layer)",
	"N4":  "negative control: a relation that is not a Product",
	"N5":  "negative control: detail rows (no aggregate) from the metrics Product",
}

func (st Statement) where() []string {
	var parts []string
	if !st.NoScope {
		parts = append(parts, fmt.Sprintf("%s = '%s'", scopeColumn, scopeValue))
	}
	for _, filter := range st.Filters {
		quoted := make([]string, len(filter.Values))
		for index, value := range filter.Values {
			quoted[index] = "'" + strings.ReplaceAll(value, "'", "''") + "'"
		}
		switch filter.Op {
		case "IN":
			parts = append(parts, fmt.Sprintf("%s IN (%s)", filter.Column, strings.Join(quoted, ", ")))
		case "=":
			parts = append(parts, fmt.Sprintf("%s = %s", filter.Column, quoted[0]))
		default: // a comparison on a number: the literal is numeric
			parts = append(parts, fmt.Sprintf("%s %s %s", filter.Column, filter.Op, filter.Values[0]))
		}
	}
	return parts
}

// WhereSQL is the WHERE condition (scope predicate included).
func (st Statement) WhereSQL() string { return strings.Join(st.where(), " AND ") }

// SQL renders the statement against relation (the Product name for the
// Gateway, the business relation for direct execution).
func (st Statement) SQL(relation string) string {
	if st.Raw != "" {
		return st.Raw
	}
	selectList := append([]string{}, st.Columns...)
	for _, agg := range st.Aggs {
		selectList = append(selectList, fmt.Sprintf("%s(%s) AS %s", agg.Func, agg.Column, agg.Alias))
	}
	sql := fmt.Sprintf("SELECT %s FROM %s", strings.Join(selectList, ", "), relation)
	if where := st.WhereSQL(); where != "" {
		sql += " WHERE " + where
	}
	if st.GroupBy && len(st.Columns) > 0 {
		sql += " GROUP BY " + strings.Join(st.Columns, ", ")
	}
	if len(st.OrderBy) > 0 {
		items := make([]string, len(st.OrderBy))
		for index, order := range st.OrderBy {
			items[index] = order.Expr
			if order.Desc {
				items[index] += " DESC"
			} else {
				items[index] += " ASC"
			}
		}
		sql += " ORDER BY " + strings.Join(items, ", ")
	}
	if st.Limit > 0 {
		sql += fmt.Sprintf(" LIMIT %d", st.Limit)
	}
	return sql
}

// GatewaySQL and DirectSQL are the two renderings compared row by row.
func (st Statement) GatewaySQL() string { return st.SQL(st.Product) }
func (st Statement) DirectSQL() string {
	if st.Product == statusProduct {
		return st.SQL(statusSource)
	}
	return st.SQL(metricsSource)
}

// Ordered: the statement's ORDER BY defines the row order to compare.
func (st Statement) Ordered() bool { return len(st.OrderBy) > 0 }

// Evidence is C(q): every column the statement filters, groups, aggregates or
// orders on, plus the scope column (always filtered).
func (st Statement) Evidence() []string {
	seen := map[string]bool{scopeColumn: true}
	for _, column := range st.Columns {
		seen[column] = true
	}
	for _, agg := range st.Aggs {
		if agg.Column != "*" {
			seen[agg.Column] = true
		}
	}
	for _, filter := range st.Filters {
		seen[filter.Column] = true
	}
	aliases := map[string]bool{}
	for _, agg := range st.Aggs {
		aliases[agg.Alias] = true
	}
	for _, order := range st.OrderBy {
		if !aliases[order.Expr] {
			seen[order.Expr] = true
		}
	}
	out := make([]string, 0, len(seen))
	for column := range seen {
		out = append(out, column)
	}
	sort.Strings(out)
	return out
}

// calendar is the month arithmetic of the synthetic mart (2025-01 onwards).
type calendar struct{ months int }

func (c calendar) month(index int) string {
	if index < 0 {
		index = 0
	}
	if index > c.months-1 {
		index = c.months - 1
	}
	return time.Date(2025, time.January, 1, 0, 0, 0, 0, time.UTC).AddDate(0, index, 0).Format("2006-01-02")
}

// latest is the index of the latest month with load_status 'loaded'
// (extend.sql leaves the last month of a multi-month mart 'loading').
func (c calendar) latest() int {
	if c.months > 1 {
		return c.months - 2
	}
	return 0
}

// back is the month index offset months before the latest loaded one.
func (c calendar) back(offset int) string { return c.month(c.latest() - offset) }

// year lists the twelve first-of-month dates of year (as a value list may
// include months the mart does not have, the way a YYYY prefix does).
func year(y int) []string {
	out := make([]string, 12)
	for m := 0; m < 12; m++ {
		out[m] = time.Date(y, time.Month(m+1), 1, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	}
	return out
}

func (c calendar) latestYear() int {
	parsed, _ := time.Parse("2006-01-02", c.back(0))
	return parsed.Year()
}

func eq(column, value string) Filter       { return Filter{Column: column, Op: "=", Values: []string{value}} }
func in(column string, v ...string) Filter { return Filter{Column: column, Op: "IN", Values: v} }
func sum(column string) Agg                { return Agg{"sum", column, "total_" + column} }

var (
	finerDimensions = []string{"segment", "tenure_band", "value_band", "cohort_flag"}
	listDimensions  = []string{"region", "channel", "account_type", "segment", "tenure_band", "value_band", "cohort_flag"}
	breakdownSums   = []Agg{sum("measure_1"), sum("measure_2"), sum("measure_3")}
	statusColumns   = []string{"order_month", "load_status", "row_count", "block_count", "loaded_at"}
)

// workload is every statement of the shape workload, in tool-call order. The
// calls mirror the application's sample calls one for one (status 1 + 3,
// value list 2, grid 3, mapping 2, trend 5, breakdown 8 = 24 tool calls),
// followed by the exploration calls and the negative controls. Parameters
// are drawn from the synthetic calendar and labels only.
func workload(c calendar) []Statement {
	var out []Statement
	add := func(st Statement) {
		if st.ID == "" {
			st.ID = st.Call
		}
		out = append(out, st)
	}
	month := func(offset int) Filter { return eq("order_month", c.back(offset)) }
	// Status lookup (2 tools).
	add(Statement{Call: "status-1", Family: "status lookup", Shape: "S01", Product: statusProduct, Columns: statusColumns,
		Filters: []Filter{eq("load_status", "loaded")}, OrderBy: []Order{{"order_month", true}, {"loaded_at", true}}, Limit: 1})
	for index, offset := range []int{0, 1, 3} {
		add(Statement{Call: fmt.Sprintf("status-%d", index+2), Family: "status lookup", Shape: "S02", Product: statusProduct,
			Columns: statusColumns, Filters: []Filter{eq("load_status", "loaded"), month(offset)},
			OrderBy: []Order{{"loaded_at", true}}, Limit: 1})
	}
	// Value list: one statement per listable dimension.
	for index, offset := range []int{0, 1} {
		call := fmt.Sprintf("valuelist-%d", index+1)
		for _, dimension := range listDimensions {
			add(Statement{ID: call + "-" + dimension, Call: call, Family: "value list", Shape: "S03", Product: metricsProduct,
				Columns: []string{dimension}, Aggs: []Agg{sum("measure_1")}, Filters: []Filter{month(offset)}, GroupBy: true,
				OrderBy: []Order{{dimension, false}}})
		}
	}
	// Grid: channel x value band x cohort for one account type.
	for index, offset := range []int{0, 2, 3} {
		add(Statement{Call: fmt.Sprintf("grid-%d", index+1), Family: "grid", Shape: "S04", Product: metricsProduct,
			Columns: []string{"channel", "value_band", "cohort_flag"}, Aggs: []Agg{sum("measure_1")}, GroupBy: true,
			Filters: []Filter{month(offset), eq("account_type", "A1"), in("value_band", "V1", "V2", "V3", "V4", "V5")}})
	}
	// Mapping check: channel x cohort for one account type.
	for index, offset := range []int{0, 1} {
		add(Statement{Call: fmt.Sprintf("mapping-%d", index+1), Family: "mapping check", Shape: "S05", Product: metricsProduct,
			Columns: []string{"channel", "cohort_flag"}, Aggs: []Agg{sum("measure_1")}, GroupBy: true,
			Filters: []Filter{month(offset), eq("account_type", "A1")}})
	}
	// Trend: month x one dimension over a year (or one month).
	y := c.latestYear()
	trend := func(index int, months []string, dimension string, filters ...Filter) {
		add(Statement{Call: fmt.Sprintf("trend-%d", index), Family: "trend", Shape: "S06", Product: metricsProduct,
			Columns: []string{"order_month", dimension}, Aggs: []Agg{sum("measure_1")}, GroupBy: true,
			Filters: append([]Filter{in("order_month", months...)}, filters...)})
	}
	trend(1, year(y), "region")
	trend(2, year(y), "cohort_flag")
	trend(3, []string{c.back(0)}, "value_band", eq("account_type", "A1"), eq("region", "R03"))
	trend(4, year(y), "channel", in("account_type", "A1", "A2"), in("region", "R03", "R07"))
	trend(5, year(y-1), "tenure_band")
	// Breakdown: one or two dimensions, three sums, scope and value filters.
	breakdown := func(index, offset int, dimensions []string, filters ...Filter) {
		shape := "S07"
		if len(dimensions) == 2 {
			shape = "S08"
		}
		add(Statement{Call: fmt.Sprintf("breakdown-%d", index), Family: "breakdown", Shape: shape, Product: metricsProduct,
			Columns: dimensions, Aggs: breakdownSums, GroupBy: true, Filters: append([]Filter{month(offset)}, filters...)})
	}
	breakdown(1, 0, []string{"region"})
	breakdown(2, 0, []string{"tenure_band", "value_band"}, eq("account_type", "A1"), eq("cohort_flag", "existing"), eq("region", "R03"))
	breakdown(3, 2, []string{"channel"}, eq("account_type", "A1"), eq("cohort_flag", "new"))
	breakdown(4, 1, []string{"tenure_band", "channel"}, eq("account_type", "A2"))
	breakdown(5, 0, []string{"channel"}) // folded channel x channel: one grouping column after dedup
	breakdown(6, 0, []string{"tenure_band", "cohort_flag"}, in("region", "R01", "R05"))
	breakdown(7, 2, []string{"value_band", "tenure_band"}, eq("account_type", "A2"), eq("cohort_flag", "new"))
	breakdown(8, 3, []string{"region"})
	// The same three calls exactly as the application renders them: without
	// the scope predicate.
	for _, index := range []int{0, 4 + 14 + 3 + 2, 4 + 14 + 3 + 2 + 5} { // status-1, trend-1, breakdown-1
		variant := out[index]
		variant.Call += "-noscope"
		variant.ID = variant.Call
		variant.NoScope = true
		add(variant)
	}
	// Exploration interface (ad hoc grouped aggregates) and derived shapes.
	add(Statement{Call: "explore-1", Family: "exploration", Shape: "S14", Product: metricsProduct, Columns: []string{"order_month"},
		Aggs: []Agg{sum("measure_1")}, GroupBy: true, OrderBy: []Order{{"order_month", false}}})
	add(Statement{Call: "explore-2", Family: "exploration", Shape: "S09", Product: metricsProduct,
		Aggs: []Agg{sum("measure_1"), {"count", "*", "row_count"}}, Filters: []Filter{month(0)}})
	add(Statement{Call: "explore-3", Family: "exploration", Shape: "S10", Product: metricsProduct, Columns: []string{"region"},
		Aggs: []Agg{sum("measure_1")}, GroupBy: true, Filters: []Filter{month(0)}, OrderBy: []Order{{"total_measure_1", true}}})
	add(Statement{Call: "explore-4", Family: "exploration", Shape: "S12", Product: metricsProduct,
		Aggs: []Agg{sum("measure_1")}, Filters: []Filter{month(0), in("region", "R01")}})
	add(Statement{Call: "explore-5", Family: "exploration", Shape: "S07", Product: metricsProduct, Columns: []string{"value_band"},
		Aggs: []Agg{sum("measure_2"), sum("measure_1")}, GroupBy: true, Filters: []Filter{month(0)}})
	add(Statement{Call: "explore-6", Family: "exploration", Shape: "S15", Product: statusProduct, Columns: []string{"order_month", "load_status"},
		Aggs: []Agg{{"count", "*", "row_count"}}, GroupBy: true})
	add(Statement{Call: "topn-1", Family: "top-n", Shape: "S11", Product: metricsProduct, Columns: []string{"channel"},
		Aggs: []Agg{sum("measure_1")}, GroupBy: true, Filters: []Filter{month(0)}, OrderBy: []Order{{"total_measure_1", true}}, Limit: 3})
	add(Statement{Call: "compare-1", Family: "period comparison", Shape: "S13", Product: metricsProduct,
		Columns: []string{"order_month", "region"}, Aggs: []Agg{sum("measure_1")}, GroupBy: true,
		Filters: []Filter{in("order_month", c.back(12), c.back(0))}})
	// Negative controls.
	add(Statement{Call: "negative-1", Family: "negative control", Shape: "N1", Product: metricsProduct, Negative: true,
		Columns: []string{"region"}, Aggs: []Agg{sum("measure_4")}, GroupBy: true, Filters: []Filter{month(0)}})
	add(Statement{Call: "negative-2", Family: "negative control", Shape: "N2", Product: metricsProduct, Negative: true,
		Columns: []string{"region"}, Aggs: []Agg{{"avg", "measure_1", "avg_measure_1"}}, GroupBy: true, Filters: []Filter{month(0)}})
	add(Statement{Call: "negative-3", Family: "negative control", Shape: "N3", Product: metricsProduct, Negative: true,
		Columns: []string{"region"}, Aggs: []Agg{sum("measure_1")}, GroupBy: true,
		Filters: []Filter{month(0), {Column: "measure_1", Op: ">", Values: []string{"1"}}}})
	add(Statement{Call: "negative-4", Family: "negative control", Shape: "N4", Product: metricsProduct, Negative: true,
		Raw: "SELECT table_name FROM information_schema.tables"})
	add(Statement{Call: "negative-5", Family: "negative control", Shape: "N5", Product: metricsProduct, Negative: true,
		Columns: []string{"region", "segment", "measure_1"}, Filters: []Filter{month(0)}, Limit: 10})
	return out
}
