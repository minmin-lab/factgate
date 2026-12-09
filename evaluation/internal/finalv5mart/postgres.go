package finalv5mart

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Postgres is the Database of a live PostgreSQL connection pool.
type Postgres struct{ Pool *pgxpool.Pool }

func (db Postgres) Count(ctx context.Context, query string) (int64, error) {
	var count int64
	err := db.Pool.QueryRow(ctx, query).Scan(&count)
	return count, err
}

func (db Postgres) Exec(ctx context.Context, statements []string) error {
	return pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
		for _, statement := range statements {
			if _, err := tx.Exec(ctx, statement); err != nil {
				return fmt.Errorf("%s: %w", firstLine(statement), err)
			}
		}
		return nil
	})
}

func firstLine(statement string) string {
	for index, char := range statement {
		if char == '\n' {
			return statement[:index]
		}
	}
	return statement
}
