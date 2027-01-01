package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// certQueries are the cert: searches of the mix; certificates() creates what they find.
var certQueries = []string{
	"cert:expires<30d", "cert:expired", "cert:weak", "cert:domain:*.client7.example", "cert:domain:www.client3.example",
	"cert:issuer:legacy", "cert:alg:rsa-1024", `cert:weak client:"Cliente 024"`, "cert:expiring type:certificate",
}

// certificates gives n active resources a certificate location: 10% weak (RSA 1024 with SHA-1),
// 3% expired and 5% expiring within 30 days, a wildcard every tenth, and one certificate per two
// resources so that fingerprints are shared.
func certificates(ctx context.Context, pool *pgxpool.Pool, n int, log *slog.Logger) error {
	start := time.Now()
	steps := []string{
		`CREATE TEMP TABLE lt_targets AS
			SELECT r.id, row_number() OVER (ORDER BY r.id) AS i, r.account_id
			FROM resources r WHERE r.deleted_at IS NULL
				AND NOT EXISTS (SELECT 1 FROM certificate_locations l WHERE l.resource_id = r.id)
			ORDER BY r.id LIMIT $1`,
		`INSERT INTO certificates (sha256, subject, issuer, serial, sans, not_before, not_after, key_algorithm, key_bits,
				signature_algorithm, self_signed)
			SELECT encode(sha256(('loadtest-' || k)::bytea), 'hex'),
				'CN=' || CASE WHEN k % 10 = 0 THEN '*.' ELSE 'www.' END || 'client' || t.account_id % 500 || '.example',
				CASE WHEN k % 10 = 1 THEN 'CN=Legacy Internal CA' ELSE 'CN=R11,O=Let''s Encrypt' END,
				to_hex(k), ARRAY[CASE WHEN k % 10 = 0 THEN '*.' ELSE 'www.' END || 'client' || t.account_id % 500 || '.example'],
				now() - interval '60 days',
				now() + CASE WHEN k % 100 < 3 THEN interval '-5 days' WHEN k % 100 < 8 THEN interval '12 days' ELSE interval '200 days' END,
				CASE WHEN k % 10 = 1 THEN 'rsa' ELSE 'ecdsa' END, CASE WHEN k % 10 = 1 THEN 1024 ELSE 256 END,
				CASE WHEN k % 10 = 1 THEN 'SHA1-RSA' ELSE 'ECDSA-SHA384' END, false
			FROM (SELECT t.*, t.i / 2 AS k FROM lt_targets t) t WHERE t.i % 2 = 0
			ON CONFLICT (sha256) DO NOTHING`,
		`INSERT INTO certificate_locations (certificate_id, resource_id, source)
			SELECT c.id, t.id, 'provider' FROM lt_targets t
			JOIN certificates c ON c.sha256 = encode(sha256(('loadtest-' || t.i / 2)::bytea), 'hex')`,
		`ANALYZE certificates`,
		`ANALYZE certificate_locations`,
	}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	for i, sql := range steps {
		var args []any
		if i == 0 {
			args = []any{n}
		}
		if _, err := conn.Exec(ctx, sql, args...); err != nil {
			return err
		}
	}
	var certs, locs int64
	if err := conn.QueryRow(ctx, "SELECT (SELECT count(*) FROM certificates), (SELECT count(*) FROM certificate_locations)").Scan(&certs, &locs); err != nil {
		return err
	}
	log.Info("certificates created", "certificates", certs, "locations", locs, "took", time.Since(start).Round(time.Second))
	return nil
}
