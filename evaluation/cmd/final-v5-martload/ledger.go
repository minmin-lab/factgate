package main

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5/pgxpool"
)

// unitCounter lists, with independent SQL on the business relations (not
// through the Gateway), the accounting units a statement reads: blocks (or
// rows) of the metrics relation, rows of the status relation, that satisfy
// its WHERE condition. Results are cached per (product, condition).
type unitCounter struct {
	pool  *pgxpool.Pool
	block bool
	mu    sync.Mutex
	cache map[string][]string
}

func (counter *unitCounter) key(product string) []string {
	if product == statusProduct {
		return []string{"order_month::text"}
	}
	key := []string{"order_month::text", "region", "channel", "account_type"}
	if !counter.block {
		key = append(key, "segment")
	}
	return key
}

// Statement is the independent unit SQL of st.
func (counter *unitCounter) Statement(st Statement) string {
	relation := metricsSource
	if st.Product == statusProduct {
		relation = statusSource
	}
	scoped := st
	scoped.NoScope = false // the units of the task's scope, whether or not the SQL names it
	where := scoped.WhereSQL()
	if st.Limit > 0 && len(st.Columns) > 0 {
		// A page (ORDER BY ... LIMIT) depends, under the exposure profile's
		// stated boundary (docs/exposure-algebra-v2.md §5.7), only on the rows
		// it outputs: units of the returned groups (or rows), not of the rows
		// ranked below the limit.
		columns := strings.Join(st.Columns, ", ")
		where += fmt.Sprintf(" AND (%s) IN (SELECT %s FROM (%s) AS page)", columns, columns, st.DirectSQL())
	}
	return fmt.Sprintf("SELECT DISTINCT concat_ws('|', %s) FROM %s WHERE %s",
		strings.Join(counter.key(st.Product), ", "), relation, where)
}

func (counter *unitCounter) Units(ctx context.Context, st Statement) ([]string, error) {
	statement := counter.Statement(st)
	counter.mu.Lock()
	units, ok := counter.cache[statement]
	counter.mu.Unlock()
	if ok {
		return units, nil
	}
	rows, err := counter.pool.Query(ctx, statement)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", statement, err)
	}
	defer rows.Close()
	for rows.Next() {
		var unit string
		if err := rows.Scan(&unit); err != nil {
			return nil, err
		}
		units = append(units, st.Product+"|"+unit)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	counter.mu.Lock()
	counter.cache[statement] = units
	counter.mu.Unlock()
	return units, nil
}

// ledger is the independent model of one task's Dependency ledger: the set
// of (unit, field) facts already charged, where field "row" is the unit's
// own fact. A statement's Dependency charge is the number of facts in
// units x ({row} u C(q)) not yet in the set; a refused statement adds nothing
// (the same set-difference replay as evaluation/budget-utility-sweep).
type ledger struct {
	fields map[string]uint32
	seen   map[string]uint32
}

func newLedger() *ledger {
	return &ledger{fields: map[string]uint32{"row": 1}, seen: map[string]uint32{}}
}

func (l *ledger) mask(evidence []string) uint32 {
	mask := l.fields["row"]
	for _, field := range evidence {
		bit, ok := l.fields[field]
		if !ok {
			bit = 1 << uint(len(l.fields))
			l.fields[field] = bit
		}
		mask |= bit
	}
	return mask
}

func popcount(value uint32) int64 {
	var count int64
	for value != 0 {
		value &= value - 1
		count++
	}
	return count
}

// Novel is the charge of reading units with evidence, without recording it.
func (l *ledger) Novel(units []string, evidence []string) int64 {
	mask := l.mask(evidence)
	var novel int64
	for _, unit := range units {
		novel += popcount(mask &^ l.seen[unit])
	}
	return novel
}

// Record adds the facts of an admitted statement.
func (l *ledger) Record(units []string, evidence []string) {
	mask := l.mask(evidence)
	for _, unit := range units {
		l.seen[unit] |= mask
	}
}

// Total is the number of facts in the ledger, and the number of distinct
// units of product among them.
func (l *ledger) Total(product string) (facts, units int64) {
	for unit, mask := range l.seen {
		facts += popcount(mask)
		if strings.HasPrefix(unit, product+"|") {
			units++
		}
	}
	return facts, units
}
