// Package finalv5mart publishes the synthetic reporting mart of the
// declared-grain experiment (E1): it freezes the row-level relation produced by
// sql/datasets/mart-v1-generate.sql and, for block grain, derives the relation
// with one row per block that a block-grain Product publishes.
//
// The rules are those of the fork's publication renderer:
//   - the frozen copy keeps every column; a text key column is COALESCEd to the
//     placeholder, other columns are copied as they are; rows are stored in key
//     order with an index on the key (and on its leading column);
//   - the block relation groups the frozen copy by the block key: a key column
//     is itself, a scope column keeps min(), a numeric measure is the block's
//     sum (0 for an all-NULL block), a finer text column reads '*', and any
//     other column keeps min().
//
// Before anything is created, two fail-closed checks run on the source
// relation, and either one refuses the publication:
//
//	(a) the placeholder that names a NULL text key must not occur as a real value
//	    in any text key column, or a NULL key and that value would be one block;
//	(b) a non-text key column must not contain NULL: no placeholder is defined for
//	    non-text keys (a date or number placeholder could collide with a real
//	    value just as well), so such rows would belong to no publishable block.
package finalv5mart

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Grain is the declared accounting grain of the published Product.
type Grain string

const (
	GrainRow   Grain = "row"
	GrainBlock Grain = "block"
)

// Field is one column of the reporting relation, with its Catalog type.
type Field struct {
	Name string
	Type string
}

// Spec names the relations and keys of one publication.
type Spec struct {
	SourceRelation string // the live row-level relation, e.g. mart.final_v5_mart_rows
	FrozenRelation string // the frozen row copy the Product reads
	BlockRelation  string // the per-block relation a block-grain publication is built from
	Fields         []Field
	RowKey         []string // entity key at row grain
	BlockKey       []string // entity key at block grain
	Scopes         []string // scope columns: kept (min) in the block relation
	Placeholder    string   // what a NULL text key reads as
	Owner          string   // NOLOGIN owner of the frozen relations; empty: not changed
	Reader         string   // role granted SELECT; empty: no grant
}

var (
	relationPattern = regexp.MustCompile(`^[a-z_][a-z0-9_]*\.[a-z_][a-z0-9_]*$`)
	namePattern     = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)
	numericTypes    = map[string]bool{"bigint": true, "integer": true, "smallint": true, "numeric": true,
		"double precision": true, "real": true}
	knownTypes = map[string]bool{"text": true, "date": true, "boolean": true,
		"timestamp without time zone": true}
)

// Key is the entity key the publication uses at grain.
func (spec Spec) Key(grain Grain) []string {
	if grain == GrainBlock {
		return append([]string(nil), spec.BlockKey...)
	}
	return append([]string(nil), spec.RowKey...)
}

// PublicationSource is the relation the snapshot compiler scans at grain.
func (spec Spec) PublicationSource(grain Grain) string {
	if grain == GrainBlock {
		return spec.BlockRelation
	}
	return spec.FrozenRelation
}

func (spec Spec) fieldType(name string) (string, bool) {
	for _, field := range spec.Fields {
		if field.Name == name {
			return field.Type, true
		}
	}
	return "", false
}

// Validate refuses a spec whose names could not be interpolated safely or
// whose keys are not columns of the relation.
func (spec Spec) Validate(grain Grain) error {
	if grain != GrainRow && grain != GrainBlock {
		return fmt.Errorf("grain must be row or block, not %q", grain)
	}
	for _, relation := range []string{spec.SourceRelation, spec.FrozenRelation, spec.BlockRelation} {
		if !relationPattern.MatchString(relation) {
			return fmt.Errorf("relation %q is not a plain schema.name", relation)
		}
	}
	for _, role := range []string{spec.Owner, spec.Reader} {
		if role != "" && !namePattern.MatchString(role) {
			return fmt.Errorf("role %q is not a plain name", role)
		}
	}
	if len(spec.Fields) == 0 {
		return errors.New("the relation has no fields")
	}
	seen := map[string]bool{}
	for _, field := range spec.Fields {
		if !namePattern.MatchString(field.Name) || seen[field.Name] {
			return fmt.Errorf("field %q is not a unique plain name", field.Name)
		}
		if !numericTypes[field.Type] && !knownTypes[field.Type] {
			return fmt.Errorf("field %s has unsupported type %q", field.Name, field.Type)
		}
		seen[field.Name] = true
	}
	key := spec.Key(grain)
	if len(key) == 0 {
		return fmt.Errorf("the %s key is empty", grain)
	}
	for _, name := range append(append([]string{}, key...), spec.Scopes...) {
		if !seen[name] {
			return fmt.Errorf("key or scope column %q is not a field", name)
		}
	}
	if spec.Placeholder == "" || strings.ContainsAny(spec.Placeholder, "\x00") {
		return errors.New("the NULL placeholder must be a non-empty string")
	}
	return nil
}

// Check is one fail-closed publication check: Query counts offending rows.
type Check struct {
	Name   string // placeholder_collision | null_non_text_key
	Column string
	Query  string
}

// Checks are the publication checks for the key used at grain, in key order.
func (spec Spec) Checks(grain Grain) ([]Check, error) {
	if err := spec.Validate(grain); err != nil {
		return nil, err
	}
	var checks []Check
	for _, name := range spec.Key(grain) {
		kind, _ := spec.fieldType(name)
		if kind == "text" {
			checks = append(checks, Check{Name: "placeholder_collision", Column: name,
				Query: fmt.Sprintf("SELECT count(*) FROM %s WHERE %s = %s", spec.SourceRelation, name, literal(spec.Placeholder))})
			continue
		}
		checks = append(checks, Check{Name: "null_non_text_key", Column: name,
			Query: fmt.Sprintf("SELECT count(*) FROM %s WHERE %s IS NULL", spec.SourceRelation, name)})
	}
	return checks, nil
}

// RefusalError is returned when a publication check finds offending rows.
type RefusalError struct {
	Check  string
	Column string
	Rows   int64
	Detail string
}

func (err *RefusalError) Error() string {
	return "publication refused: " + err.Detail
}

func refusal(spec Spec, check Check, rows int64) error {
	var detail string
	switch check.Name {
	case "placeholder_collision":
		detail = fmt.Sprintf("the NULL placeholder %q occurs as a real value in key column %s (%d rows); "+
			"a NULL key and that value would be published as one block. Choose a placeholder that does not occur in the data",
			spec.Placeholder, check.Column, rows)
	default:
		detail = fmt.Sprintf("non-text key column %s has %d NULL values; only text key columns have a NULL placeholder, "+
			"so these rows would belong to no publishable block. Fill or exclude them before publishing",
			check.Column, rows)
	}
	return &RefusalError{Check: check.Name, Column: check.Column, Rows: rows, Detail: detail}
}

// Database is what publishing needs from a PostgreSQL connection.
type Database interface {
	Count(ctx context.Context, query string) (int64, error)
	// Exec runs statements in one transaction.
	Exec(ctx context.Context, statements []string) error
}

// RunChecks runs every check and refuses on the first offending one.
func RunChecks(ctx context.Context, db Database, spec Spec, grain Grain) error {
	checks, err := spec.Checks(grain)
	if err != nil {
		return err
	}
	for _, check := range checks {
		rows, err := db.Count(ctx, check.Query)
		if err != nil {
			return fmt.Errorf("publication check %s on %s: %w", check.Name, check.Column, err)
		}
		if rows != 0 {
			return refusal(spec, check, rows)
		}
	}
	return nil
}

// Statements create the frozen copy (and, at block grain, the block relation),
// hand them to the owner, grant the reader and analyze them.
func (spec Spec) Statements(grain Grain) ([]string, error) {
	if err := spec.Validate(grain); err != nil {
		return nil, err
	}
	key := spec.Key(grain)
	isKey := map[string]bool{}
	for _, name := range key {
		isKey[name] = true
	}
	whole := make([]string, 0, len(spec.Fields))
	for _, field := range spec.Fields {
		if isKey[field.Name] && field.Type == "text" {
			whole = append(whole, fmt.Sprintf("COALESCE(%s, %s) AS %s", field.Name, literal(spec.Placeholder), field.Name))
		} else {
			whole = append(whole, field.Name)
		}
	}
	keyList := strings.Join(key, ", ")
	statements := []string{
		fmt.Sprintf("CREATE MATERIALIZED VIEW %s AS\nSELECT %s\nFROM %s\nORDER BY %s",
			spec.FrozenRelation, strings.Join(whole, ",\n       "), spec.SourceRelation, keyList),
		fmt.Sprintf("CREATE INDEX ON %s (%s)", spec.FrozenRelation, keyList),
	}
	if len(key) > 1 {
		statements = append(statements, fmt.Sprintf("CREATE INDEX ON %s (%s)", spec.FrozenRelation, key[0]))
	}
	relations := []string{spec.FrozenRelation}
	if grain == GrainBlock {
		scopes := map[string]bool{}
		for _, name := range spec.Scopes {
			scopes[name] = true
		}
		perBlock := make([]string, 0, len(spec.Fields))
		for _, field := range spec.Fields {
			switch {
			case isKey[field.Name]:
				perBlock = append(perBlock, field.Name)
			case scopes[field.Name]:
				perBlock = append(perBlock, fmt.Sprintf("min(%s) AS %s", field.Name, field.Name))
			case numericTypes[field.Type]:
				perBlock = append(perBlock, fmt.Sprintf("COALESCE(sum(%s), 0)::%s AS %s", field.Name, field.Type, field.Name))
			case field.Type == "text":
				perBlock = append(perBlock, fmt.Sprintf("'*'::text AS %s", field.Name))
			default:
				perBlock = append(perBlock, fmt.Sprintf("min(%s) AS %s", field.Name, field.Name))
			}
		}
		statements = append(statements,
			fmt.Sprintf("CREATE MATERIALIZED VIEW %s AS\nSELECT %s\nFROM %s\nGROUP BY %s\nORDER BY %s",
				spec.BlockRelation, strings.Join(perBlock, ",\n       "), spec.FrozenRelation, keyList, keyList),
			fmt.Sprintf("CREATE UNIQUE INDEX ON %s (%s)", spec.BlockRelation, keyList))
		relations = append(relations, spec.BlockRelation)
	}
	for _, relation := range relations {
		if spec.Owner != "" {
			statements = append(statements, fmt.Sprintf("ALTER MATERIALIZED VIEW %s OWNER TO %s", relation, spec.Owner))
		}
		if spec.Reader != "" {
			statements = append(statements, fmt.Sprintf("GRANT SELECT ON %s TO %s", relation, spec.Reader))
		}
	}
	for _, relation := range relations {
		statements = append(statements, "ANALYZE "+relation)
	}
	return statements, nil
}

// Publish runs the checks and, only if both pass, creates the publication
// relations in one transaction.
func Publish(ctx context.Context, db Database, spec Spec, grain Grain) error {
	if err := RunChecks(ctx, db, spec, grain); err != nil {
		return err
	}
	statements, err := spec.Statements(grain)
	if err != nil {
		return err
	}
	return db.Exec(ctx, statements)
}

func literal(text string) string {
	return "'" + strings.ReplaceAll(text, "'", "''") + "'"
}
