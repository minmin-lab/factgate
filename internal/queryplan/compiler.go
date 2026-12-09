package queryplan

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var identifier = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// MaxRawPredicateLiterals bounds parser/compiler work before V5 atom
// deduplication applies the (possibly lower) signed Catalog limit.
const MaxRawPredicateLiterals = 20000

type Product struct {
	Name              string
	Columns           map[string]struct{}
	AllowedAggregates map[string]struct{}
	ColumnTypes       map[string]string
	ColumnCollations  map[string]string
	CollationVersions map[string]string
	SourceNamespace   string
	Snapshot          string
	StableRole        string
	StableEntityKey   []string
	// BlockEntityKey: several rows of the product share a StableEntityKey, and
	// dependency is accounted per key (Catalog entity_key_granularity: block).
	BlockEntityKey bool
	LineageDigest  string
	// RequiredEvidence contains Catalog-mandated dependency fields (for
	// example scope columns) that are not necessarily selected by the plan.
	RequiredEvidence []string
	// SnapshotPublication and SidecarManifestDigest bind a future physical
	// row-handle projection to an immutable Catalog publication. Queryplan does
	// not invent a sidecar JOIN when these identifiers are absent.
	SnapshotPublication   string
	SidecarManifestDigest string
}

type QueryPlan struct {
	Product    string      `json:"product"`
	From       *From       `json:"from,omitempty"`
	Columns    []string    `json:"columns"`
	// Derived are P9.D arithmetic projection columns (derived Release
	// cells). A plan without them keeps its V3/V4 bytes and hashes.
	Derived    []DerivedColumn `json:"derived,omitempty"`
	Aggregates []Aggregate `json:"aggregates,omitempty"`
	Filters    []Filter    `json:"filters,omitempty"`
	GroupBy    []string    `json:"group_by,omitempty"`
	// Having filters aggregate outputs after grouping. Each filter names an
	// aggregate by its alias; the emitted SQL repeats the aggregate expression.
	Having  []Filter `json:"having,omitempty"`
	OrderBy []Order  `json:"order_by,omitempty"`
	Limit   int      `json:"limit,omitempty"`
	Offset  int      `json:"offset,omitempty"`
}

// From is the closed multi-product input grammar. Exactly one member must be
// present. Scan is useful as the explicit, role-qualified form of the legacy
// Product input. Join is the legacy two-source spelling, JoinMany is a flat
// connected INNER-equijoin graph, and UnionDistinct remains a two-branch
// operator; arbitrary SQL trees never cross this public boundary.
type From struct {
	Scan          *Scan          `json:"scan,omitempty"`
	Join          *Join          `json:"join,omitempty"`
	JoinMany      *JoinMany      `json:"join_many,omitempty"`
	UnionDistinct *UnionDistinct `json:"union_distinct,omitempty"`
}

type Scan struct {
	Product string   `json:"product"`
	Role    string   `json:"role"`
	Filters []Filter `json:"filters,omitempty"`
}

type Join struct {
	Left  Scan            `json:"left"`
	Right Scan            `json:"right"`
	On    []JoinPredicate `json:"on"`
}

// JoinMany is the closed, flat multi-product INNER-equijoin grammar. Sources
// and predicates are canonicalized before compilation. MaxJoinSources is an
// operational complexity guard; it does not otherwise restrict graph shape.
type JoinMany struct {
	Sources []Scan          `json:"sources"`
	On      []JoinPredicate `json:"on"`
}

type JoinPredicate struct {
	Left  string `json:"left"`
	Right string `json:"right"`
}

// UnionDistinct defines the complete tuple used by PostgreSQL duplicate
// elimination. QueryPlan.Columns may expose only a subset, but every field in
// Columns remains part of positive-output dependency accounting.
type UnionDistinct struct {
	Role    string   `json:"role"`
	Columns []string `json:"columns"`
	Left    Scan     `json:"left"`
	Right   Scan     `json:"right"`
}

// DerivedColumn is one admitted arithmetic projection: an exact-typed
// expression over approved columns and typed literals, selected under an
// alias. Its Release identity is the derived-fact path; its Dependency
// footprint is the argument columns' evidence cells.
type DerivedColumn struct {
	Expr    *DerivedExpr `json:"expr"`
	Alias   string       `json:"alias"`
	SQLType string       `json:"sql_type"`
}

type Aggregate struct {
	Function       string `json:"function"`
	Column         string `json:"column"`
	Alias          string `json:"alias"`
	ResultEncoding string `json:"result_encoding,omitempty"`
	// Distinct is COUNT(DISTINCT column); no other aggregate admits it.
	Distinct bool `json:"distinct,omitempty"`
	// DerivedArg is a P9.D arithmetic aggregate argument (SUM over an exact
	// derived measure). When set, Column must be empty; only SUM admits it.
	DerivedArg *DerivedExpr `json:"derived_arg,omitempty"`
}

// AggregateSQLArgument renders the aggregate's argument list for SQL emission.
func aggregateSQLArgument(aggregate Aggregate, quotedColumn string) (string, error) {
	fn := strings.ToLower(strings.TrimSpace(aggregate.Function))
	if aggregate.Distinct {
		if fn != "count" || aggregate.Column == "*" {
			return "", fmt.Errorf("DISTINCT is admitted for COUNT over one column only, not %s(%s)", fn, aggregate.Column)
		}
		return "DISTINCT " + quotedColumn, nil
	}
	return quotedColumn, nil
}

// aggregateExpressionText is the canonical spelling used by normal forms,
// result names, and predicate atoms: fn(column) or count(distinct column).
func aggregateExpressionText(aggregate Aggregate, column string) string {
	fn := strings.ToLower(strings.TrimSpace(aggregate.Function))
	if aggregate.Distinct {
		return fn + "(distinct " + column + ")"
	}
	return fn + "(" + column + ")"
}

// NumericTextResultEncoding is the one non-identity aggregate presentation
// admitted by the ordered grouped-join profile. It preserves an exact NUMERIC SUM's
// mathematical exposure type while PostgreSQL emits its wire text form.
const NumericTextResultEncoding = "postgresql-numeric-text-v1"

type Filter struct {
	Column string `json:"column"`
	Op     string `json:"op"`
	Value  any    `json:"value"`
}

type Order struct {
	Column    string `json:"column"`
	Direction string `json:"direction"`
}

func Compile(plan QueryPlan, product Product) (string, error) {
	if plan.From != nil {
		return "", errors.New("multi-product QueryPlan requires CompileRelational")
	}
	if plan.Product != product.Name {
		return "", errors.New("query plan product is not approved")
	}
	if !safeIdentifier(product.Name) {
		return "", errors.New("invalid product identifier")
	}
	if len(plan.Columns)+len(plan.Aggregates) == 0 {
		return "", errors.New("empty select list")
	}
	if plan.Limit < 0 || plan.Offset < 0 {
		return "", errors.New("limit and offset cannot be negative")
	}
	selects := make([]string, 0, len(plan.Columns)+len(plan.Aggregates))
	selectNames := make(map[string]struct{}, len(plan.Columns)+len(plan.Aggregates))
	selectedColumns := make(map[string]struct{}, len(plan.Columns))
	aggregateSQL := make(map[string]string, len(plan.Aggregates))
	for _, column := range plan.Columns {
		if err := allowedColumn(column, product); err != nil {
			return "", err
		}
		if _, duplicate := selectNames[column]; duplicate {
			return "", fmt.Errorf("duplicate select name %q", column)
		}
		selectNames[column] = struct{}{}
		selectedColumns[column] = struct{}{}
		selects = append(selects, quoteIdentifier(column))
	}
	for _, derived := range plan.Derived {
		if derived.Expr == nil || derived.Expr.SQLType != derived.SQLType {
			return "", errors.New("derived column must carry its expression's exact type")
		}
		if !safeIdentifier(derived.Alias) {
			return "", errors.New("derived alias is invalid")
		}
		if _, duplicate := selectNames[derived.Alias]; duplicate {
			return "", fmt.Errorf("duplicate select name %q", derived.Alias)
		}
		expression, err := DerivedSQL(derived.Expr, func(column string) (string, error) {
			if err := allowedColumn(column, product); err != nil {
				return "", err
			}
			return quoteIdentifier(column), nil
		})
		if err != nil {
			return "", err
		}
		selectNames[derived.Alias] = struct{}{}
		selects = append(selects, expression+" AS "+quoteIdentifier(derived.Alias))
	}
	for _, aggregate := range plan.Aggregates {
		if aggregate.ResultEncoding != "" {
			return "", errors.New("aggregate result casts are outside the single-product QueryPlan fragment")
		}
		fn := strings.ToLower(aggregate.Function)
		if _, ok := product.AllowedAggregates[fn]; !ok || !safeIdentifier(fn) {
			return "", fmt.Errorf("aggregate %q is not allowed", aggregate.Function)
		}
		if aggregate.DerivedArg != nil {
			if fn != "sum" || aggregate.Column != "" || aggregate.Distinct {
				return "", errors.New("a derived aggregate argument is admitted for plain SUM only")
			}
			expression, err := DerivedSQL(aggregate.DerivedArg, func(column string) (string, error) {
				if err := allowedColumn(column, product); err != nil {
					return "", err
				}
				return quoteIdentifier(column), nil
			})
			if err != nil {
				return "", err
			}
			if !safeIdentifier(aggregate.Alias) {
				return "", errors.New("aggregate alias is invalid")
			}
			if _, duplicate := selectNames[aggregate.Alias]; duplicate {
				return "", fmt.Errorf("duplicate select name %q", aggregate.Alias)
			}
			selectNames[aggregate.Alias] = struct{}{}
			aggregateSQL[aggregate.Alias] = fn + "(" + expression + ")"
			selects = append(selects, fn+"("+expression+") AS "+quoteIdentifier(aggregate.Alias))
			continue
		}
		argument := ""
		if aggregate.Column == "*" {
			if fn != "count" {
				return "", fmt.Errorf("aggregate %q does not accept *", aggregate.Function)
			}
			argument = "*"
		} else {
			if err := allowedColumn(aggregate.Column, product); err != nil {
				return "", err
			}
			argument = quoteIdentifier(aggregate.Column)
		}
		argument, err := aggregateSQLArgument(aggregate, argument)
		if err != nil {
			return "", err
		}
		if !safeIdentifier(aggregate.Alias) {
			return "", errors.New("aggregate alias is invalid")
		}
		if _, duplicate := selectNames[aggregate.Alias]; duplicate {
			return "", fmt.Errorf("duplicate select name %q", aggregate.Alias)
		}
		selectNames[aggregate.Alias] = struct{}{}
		aggregateSQL[aggregate.Alias] = fn + "(" + argument + ")"
		selects = append(selects, fn+"("+argument+") AS "+quoteIdentifier(aggregate.Alias))
	}

	var b strings.Builder
	b.WriteString("SELECT ")
	b.WriteString(strings.Join(selects, ", "))
	b.WriteString(" FROM ")
	b.WriteString(quoteIdentifier(product.Name))
	if len(plan.Filters) > 0 {
		filters := make([]string, 0, len(plan.Filters))
		for _, filter := range plan.Filters {
			if err := allowedColumn(filter.Column, product); err != nil {
				return "", err
			}
			op := strings.ToUpper(strings.TrimSpace(filter.Op))
			switch op {
			case "=", "!=", "<>", "<", "<=", ">", ">=":
				literal, err := sqlLiteral(filter.Value)
				if err != nil {
					return "", err
				}
				filters = append(filters, quoteIdentifier(filter.Column)+" "+op+" "+literal)
			case "LIKE":
				if _, ok := filter.Value.(string); !ok {
					return "", errors.New("LIKE requires a string literal")
				}
				literal, err := sqlLiteral(filter.Value)
				if err != nil {
					return "", err
				}
				filters = append(filters, quoteIdentifier(filter.Column)+" "+op+" "+literal)
			case "IN", "NOT IN":
				values, ok := filter.Value.([]any)
				if !ok || len(values) == 0 || len(values) > MaxRawPredicateLiterals {
					return "", fmt.Errorf("IN requires a non-empty JSON array of at most %d values", MaxRawPredicateLiterals)
				}
				literals := make([]string, 0, len(values))
				for _, value := range values {
					literal, err := sqlLiteral(value)
					if err != nil {
						return "", err
					}
					literals = append(literals, literal)
				}
				filters = append(filters, quoteIdentifier(filter.Column)+" "+op+" ("+strings.Join(literals, ", ")+")")
			default:
				return "", fmt.Errorf("filter operator %q is not allowed", filter.Op)
			}
		}
		b.WriteString(" WHERE ")
		b.WriteString(strings.Join(filters, " AND "))
	}
	if len(plan.GroupBy) > 0 {
		groups := make([]string, 0, len(plan.GroupBy))
		grouped := make(map[string]struct{}, len(plan.GroupBy))
		for _, column := range plan.GroupBy {
			if err := allowedColumn(column, product); err != nil {
				return "", err
			}
			if _, duplicate := grouped[column]; duplicate {
				return "", fmt.Errorf("duplicate group column %q", column)
			}
			grouped[column] = struct{}{}
			groups = append(groups, quoteIdentifier(column))
		}
		for column := range selectedColumns {
			if _, ok := grouped[column]; !ok {
				return "", fmt.Errorf("selected column %q is not grouped", column)
			}
		}
		b.WriteString(" GROUP BY ")
		b.WriteString(strings.Join(groups, ", "))
	} else if len(plan.Aggregates) > 0 && len(plan.Columns) > 0 {
		return "", errors.New("selected columns require group_by when aggregates are present")
	}
	if len(plan.Having) > 0 {
		if len(plan.Aggregates) == 0 {
			return "", errors.New("having requires aggregates")
		}
		havings := make([]string, 0, len(plan.Having))
		for _, filter := range plan.Having {
			expression, present := aggregateSQL[filter.Column]
			if !present {
				return "", fmt.Errorf("having column %q is not a selected aggregate alias", filter.Column)
			}
			op := strings.ToUpper(strings.TrimSpace(filter.Op))
			switch op {
			case "=", "!=", "<>", "<", "<=", ">", ">=":
			default:
				return "", fmt.Errorf("having operator %q is not supported", filter.Op)
			}
			literal, err := sqlLiteral(filter.Value)
			if err != nil {
				return "", err
			}
			havings = append(havings, expression+" "+op+" "+literal)
		}
		b.WriteString(" HAVING ")
		b.WriteString(strings.Join(havings, " AND "))
	}
	if len(plan.OrderBy) > 0 {
		orders := make([]string, 0, len(plan.OrderBy))
		ordered := make(map[string]struct{}, len(plan.OrderBy))
		for _, order := range plan.OrderBy {
			if _, ok := selectNames[order.Column]; !ok {
				return "", fmt.Errorf("order column %q is not selected", order.Column)
			}
			if _, duplicate := ordered[order.Column]; duplicate {
				return "", fmt.Errorf("duplicate order column %q", order.Column)
			}
			ordered[order.Column] = struct{}{}
			direction := strings.ToUpper(order.Direction)
			if direction == "" {
				direction = "ASC"
			}
			if direction != "ASC" && direction != "DESC" {
				return "", errors.New("invalid order direction")
			}
			orders = append(orders, quoteIdentifier(order.Column)+" "+direction)
		}
		b.WriteString(" ORDER BY ")
		b.WriteString(strings.Join(orders, ", "))
	}
	if plan.Limit > 0 {
		b.WriteString(" LIMIT ")
		b.WriteString(strconv.Itoa(plan.Limit))
	}
	if plan.Offset > 0 {
		b.WriteString(" OFFSET ")
		b.WriteString(strconv.Itoa(plan.Offset))
	}
	return b.String(), nil
}

func allowedColumn(column string, product Product) error {
	if !safeIdentifier(column) {
		return fmt.Errorf("invalid column %q", column)
	}
	if _, ok := product.Columns[column]; !ok {
		return fmt.Errorf("column %q is not approved", column)
	}
	return nil
}

func safeIdentifier(value string) bool { return identifier.MatchString(value) }

func quoteIdentifier(value string) string { return `"` + value + `"` }

func sqlLiteral(value any) (string, error) {
	switch typed := value.(type) {
	case nil:
		return "NULL", nil
	case string:
		if len(typed) > 4096 || strings.IndexByte(typed, 0) >= 0 {
			return "", errors.New("string literal is invalid")
		}
		escaped := strings.ReplaceAll(typed, `\`, `\\`)
		escaped = strings.ReplaceAll(escaped, "'", "''")
		return "E'" + escaped + "'", nil
	case bool:
		if typed {
			return "TRUE", nil
		}
		return "FALSE", nil
	case float64:
		return strconv.FormatFloat(typed, 'g', -1, 64), nil
	case json.Number:
		if _, err := strconv.ParseFloat(string(typed), 64); err != nil {
			return "", errors.New("numeric literal is invalid")
		}
		return string(typed), nil
	default:
		return "", fmt.Errorf("literal type %T is not supported", value)
	}
}
