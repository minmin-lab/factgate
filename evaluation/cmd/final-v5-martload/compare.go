package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	dateOnly  = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2})(?:[T ]00:00:00(?:\.0+)?(?:Z|[+-]00(?::?00)?)?)?$`)
	timestamp = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2})[T ](\d{2}:\d{2}:\d{2})(?:\.0+)?(?:Z|[+-]00(?::?00)?)?$`)
)

// normalCell compares values, not text: numbers to six decimal places, a
// date as YYYY-MM-DD, a timestamp as YYYY-MM-DDTHH:MM:SS (both sides are
// timezone-free), NULL as a marker.
func normalCell(value any) string {
	var text string
	switch typed := value.(type) {
	case nil:
		return "\x00NULL"
	case json.Number:
		text = typed.String()
	case string:
		text = typed
	case bool:
		return fmt.Sprint(typed)
	case float64:
		text = fmt.Sprint(typed)
	default:
		encoded, _ := json.Marshal(typed)
		text = string(encoded)
	}
	if rat, ok := new(big.Rat).SetString(text); ok {
		return rat.FloatString(6)
	}
	if match := dateOnly.FindStringSubmatch(text); match != nil {
		return match[1]
	}
	if match := timestamp.FindStringSubmatch(text); match != nil {
		return match[1] + "T" + match[2]
	}
	return text
}

func normalRows(rows [][]any) []string {
	out := make([]string, len(rows))
	for index, row := range rows {
		cells := make([]string, len(row))
		for column, value := range row {
			cells[column] = normalCell(value)
		}
		out[index] = strings.Join(cells, "\x1f")
	}
	return out
}

// directRows executes sql on the business database (simple protocol, so
// every value arrives in PostgreSQL's text form).
func directRows(ctx context.Context, pool *pgxpool.Pool, sql string) ([][]any, error) {
	rows, err := pool.Query(ctx, sql, pgx.QueryExecModeSimpleProtocol)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out [][]any
	for rows.Next() {
		raw := rows.RawValues()
		row := make([]any, len(raw))
		for index, value := range raw {
			if value == nil {
				row[index] = nil
			} else {
				row[index] = string(value)
			}
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// compareRows reports whether the Gateway's rows equal the direct rows:
// in order when ordered, as multisets otherwise.
func compareRows(gateway, direct [][]any, ordered bool) (bool, string) {
	got, want := normalRows(gateway), normalRows(direct)
	if len(got) != len(want) {
		return false, fmt.Sprintf("%d rows through the Gateway, %d direct", len(got), len(want))
	}
	if !ordered {
		sort.Strings(got)
		sort.Strings(want)
	}
	for index := range got {
		if got[index] != want[index] {
			return false, fmt.Sprintf("row %d differs: gateway %q, direct %q", index,
				strings.ReplaceAll(got[index], "\x1f", " | "), strings.ReplaceAll(want[index], "\x1f", " | "))
		}
	}
	return true, ""
}
