package main

import (
	"strings"
	"testing"

	"github.com/nachrivcost/cloudminati/internal/dbtest"
)

func TestCompare(t *testing.T) {
	ctx := t.Context()
	pool := dbtest.Pool(t)
	for _, q := range []string{
		"CREATE TABLE kept (id int, v text)",
		"INSERT INTO kept VALUES (1, 'a'), (2, 'b, with comma')",
		"CREATE TABLE lost (id int, v text)",
		"INSERT INTO lost VALUES (1, 'a'), (2, 'b'), (2, 'b')",
		"CREATE TABLE dropped (id int, v text, old text)",
		"INSERT INTO dropped VALUES (1, 'a', 'x')",
		"CREATE TABLE widened (id int, v varchar(10))",
		"INSERT INTO widened VALUES (1, 'a')",
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := saveSnapshot(ctx, pool); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"ALTER TABLE kept ADD COLUMN extra text DEFAULT 'new'",
		"INSERT INTO kept VALUES (3, 'added')",
		"DELETE FROM lost WHERE ctid IN (SELECT ctid FROM lost WHERE id = 2 LIMIT 1)",
		"UPDATE lost SET v = 'changed' WHERE id = 1",
		"ALTER TABLE dropped DROP COLUMN old",
		"ALTER TABLE widened ALTER COLUMN v TYPE text",
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}

	problems, err := compare(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(problems, "\n")
	if len(problems) != 2 || !strings.Contains(got, "column dropped.old was dropped") ||
		!strings.Contains(got, "table lost: old rows missing or changed [(1,a) (2,b)]") {
		t.Fatalf("problems:\n%s", got)
	}

	old := exceptions
	t.Cleanup(func() { exceptions = old })
	exceptions = "dropped.old  # contract\nlost\n"
	if problems, err = compare(ctx, pool); err != nil || len(problems) != 0 {
		t.Fatalf("with exceptions: %v, %v", problems, err)
	}
}
