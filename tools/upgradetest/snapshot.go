package main

import (
	"bufio"
	"context"
	_ "embed"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// exceptions lists the tables and columns that a migration may drop or rewrite on purpose: the
// contract step of an expand/contract change. One "table" or "table.column" per line.
//
//go:embed exceptions.txt
var exceptions string

// The copy of the old data lives in its own schema of the same database.
const before = "upgrade_before"

type tableCols struct {
	name    string
	columns []string
}

func tables(ctx context.Context, pool *pgxpool.Pool, schema string) (map[string][]string, error) {
	rows, err := pool.Query(ctx, `SELECT c.relname::text, array_agg(a.attname::text ORDER BY a.attnum)
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
		WHERE n.nspname = $1 AND c.relkind IN ('r', 'p') AND NOT c.relispartition
			AND c.relname <> 'goose_db_version'
		GROUP BY c.relname`, schema)
	if err != nil {
		return nil, err
	}
	ts, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (tableCols, error) {
		var t tableCols
		return t, r.Scan(&t.name, &t.columns)
	})
	m := map[string][]string{}
	for _, t := range ts {
		m[t.name] = t.columns
	}
	return m, err
}

// saveSnapshot copies every table of the public schema and returns how many rows it copied.
func saveSnapshot(ctx context.Context, pool *pgxpool.Pool) (int64, error) {
	ts, err := tables(ctx, pool, "public")
	if err != nil {
		return 0, err
	}
	if _, err := pool.Exec(ctx, "CREATE SCHEMA "+before); err != nil {
		return 0, err
	}
	var total int64
	for name := range ts {
		tag, err := pool.Exec(ctx, fmt.Sprintf("CREATE TABLE %s AS TABLE %s",
			pgx.Identifier{before, name}.Sanitize(), pgx.Identifier{"public", name}.Sanitize()))
		if err != nil {
			return 0, fmt.Errorf("copy %s: %w", name, err)
		}
		total += tag.RowsAffected()
	}
	return total, nil
}

// compare checks every old row against the upgraded tables, on the columns both still have.
func compare(ctx context.Context, pool *pgxpool.Pool) ([]string, error) {
	old, err := tables(ctx, pool, before)
	if err != nil {
		return nil, err
	}
	now, err := tables(ctx, pool, "public")
	if err != nil {
		return nil, err
	}
	allowed := allowedChanges()
	names := make([]string, 0, len(old))
	for n := range old {
		names = append(names, n)
	}
	slices.Sort(names)
	var problems []string
	for _, name := range names {
		if allowed[name] {
			continue
		}
		cols, ok := now[name]
		if !ok {
			problems = append(problems, fmt.Sprintf("table %s was dropped", name))
			continue
		}
		var kept []string
		for _, c := range old[name] {
			switch {
			case allowed[name+"."+c]:
			case !slices.Contains(cols, c):
				problems = append(problems, fmt.Sprintf("column %s.%s was dropped", name, c))
			default:
				kept = append(kept, c)
			}
		}
		if len(kept) == 0 {
			continue
		}
		if d, err := diff(ctx, pool, name, kept); err != nil {
			return nil, err
		} else if d != "" {
			problems = append(problems, fmt.Sprintf("table %s: %s", name, d))
		}
	}
	return problems, nil
}

// diff compares the rows as text, so that a column whose type was widened still matches.
func diff(ctx context.Context, pool *pgxpool.Pool, name string, cols []string) (string, error) {
	sel := make([]string, len(cols))
	for i, c := range cols {
		sel[i] = pgx.Identifier{c}.Sanitize() + "::text"
	}
	row := "ROW(" + strings.Join(sel, ", ") + ")::text"
	o, n := pgx.Identifier{before, name}.Sanitize(), pgx.Identifier{"public", name}.Sanitize()
	var missing, changed []string
	q := `SELECT coalesce(array_agg(r), '{}') FROM (SELECT r FROM (SELECT %[1]s AS r FROM %[2]s
		EXCEPT ALL SELECT %[1]s FROM %[3]s) d ORDER BY r LIMIT 3) x`
	if err := pool.QueryRow(ctx, fmt.Sprintf(q, row, o, n)).Scan(&missing); err != nil {
		return "", fmt.Errorf("compare %s: %w", name, err)
	}
	if len(missing) == 0 {
		return "", nil
	}
	// Rows added by the new version are fine; rows of the old version that differ are shown.
	if err := pool.QueryRow(ctx, fmt.Sprintf(q, row, n, o)).Scan(&changed); err != nil {
		return "", fmt.Errorf("compare %s: %w", name, err)
	}
	return fmt.Sprintf("old rows missing or changed %v; rows only after the upgrade %v", missing, changed), nil
}

func dropSnapshot(ctx context.Context, pool *pgxpool.Pool) error {
	_, err := pool.Exec(ctx, "DROP SCHEMA "+before+" CASCADE")
	return err
}

func allowedChanges() map[string]bool {
	m := map[string]bool{}
	sc := bufio.NewScanner(strings.NewReader(exceptions))
	for sc.Scan() {
		line, _, _ := strings.Cut(sc.Text(), "#")
		if f := strings.Fields(line); len(f) > 0 {
			m[f[0]] = true
		}
	}
	return m
}
