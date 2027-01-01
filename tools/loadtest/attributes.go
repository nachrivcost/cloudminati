package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// attrQueries are the attr: searches of the mix; attributes() creates what they ask for.
var attrQueries = []string{
	"attr:CMS=true", "attr:CMS=false", "attr:Coste>9000", "attr:Coste<=100", "attr:Stack=php",
	`attr:"Nivel de soporte=Gold"`, "attr:CMS=true type:vm", "attr:Stack=go region:eu-west-1",
}

// attributes defines custom attributes and gives values to a share of the active resources,
// every client and a third of the accounts.
func attributes(ctx context.Context, pool *pgxpool.Pool, log *slog.Logger) error {
	start := time.Now()
	steps := []string{
		`INSERT INTO attribute_definitions (name, type, levels, options) VALUES
			('CMS', 'bool', '{resource}', '{}'), ('Coste', 'number', '{resource}', '{}'),
			('Stack', 'multi_enum', '{resource}', '{php,go,java,python}'),
			('Nivel de soporte', 'enum', '{client,account}', '{Gold,Silver,Bronze}')
			ON CONFLICT DO NOTHING`,
		`INSERT INTO attribute_values (definition_id, resource_id, value_bool)
			SELECT d.id, r.id, r.id % 2 = 0 FROM resources r, attribute_definitions d
			WHERE d.name = 'CMS' AND r.deleted_at IS NULL AND r.id % 5 = 0 ON CONFLICT DO NOTHING`,
		`INSERT INTO attribute_values (definition_id, resource_id, value_number)
			SELECT d.id, r.id, (r.id * 7919) % 10000 FROM resources r, attribute_definitions d
			WHERE d.name = 'Coste' AND r.deleted_at IS NULL AND r.id % 2 = 0 ON CONFLICT DO NOTHING`,
		`INSERT INTO attribute_values (definition_id, resource_id, value_options)
			SELECT d.id, r.id, CASE r.id % 4 WHEN 0 THEN '{php}'::text[] WHEN 1 THEN '{go}' WHEN 2 THEN '{java,php}' ELSE '{python}' END
			FROM resources r, attribute_definitions d
			WHERE d.name = 'Stack' AND r.deleted_at IS NULL AND r.id % 10 = 0 ON CONFLICT DO NOTHING`,
		`INSERT INTO attribute_values (definition_id, client_id, value_text)
			SELECT d.id, c.id, (ARRAY['Gold', 'Silver', 'Bronze'])[1 + c.id % 3] FROM clients c, attribute_definitions d
			WHERE d.name = 'Nivel de soporte' ON CONFLICT DO NOTHING`,
		`INSERT INTO attribute_values (definition_id, account_id, value_text)
			SELECT d.id, a.id, (ARRAY['Gold', 'Silver', 'Bronze'])[1 + a.id % 3] FROM cloud_accounts a, attribute_definitions d
			WHERE d.name = 'Nivel de soporte' AND a.id % 3 = 0 ON CONFLICT DO NOTHING`,
		`ANALYZE attribute_values`,
	}
	for _, sql := range steps {
		if _, err := pool.Exec(ctx, sql); err != nil {
			return err
		}
	}
	var n int64
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM attribute_values").Scan(&n); err != nil {
		return err
	}
	log.Info("attribute values created", "values", n, "took", time.Since(start).Round(time.Second))
	return nil
}
