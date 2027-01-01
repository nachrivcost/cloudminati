-- name: CreateDiscoverySource :one
INSERT INTO discovery_sources (provider, kind, external_id, name, connection_id, role_arn, next_run_at)
VALUES (@provider, @kind, @external_id, @name, @connection_id, sqlc.narg(role_arn), @next_run_at::timestamptz)
RETURNING *;

-- name: GetDiscoverySource :one
SELECT * FROM discovery_sources WHERE id = @id;

-- name: ListDiscoverySources :many
SELECT * FROM discovery_sources ORDER BY provider, lower(name);

-- name: DeleteDiscoverySource :execrows
DELETE FROM discovery_sources WHERE id = @id;

-- name: DueDiscoverySources :many
SELECT id, next_run_at, interval_seconds FROM discovery_sources
WHERE next_run_at <= @now::timestamptz
ORDER BY next_run_at;

-- name: SetDiscoveryNextRun :exec
UPDATE discovery_sources SET next_run_at = @next_at::timestamptz WHERE id = @id;

-- name: FinishDiscovery :one
UPDATE discovery_sources
SET last_run_at = @ran_at::timestamptz, last_status = @status::text, last_error = sqlc.narg(last_error), last_found = sqlc.narg(last_found)
WHERE id = @id
RETURNING *;

-- name: AccountsByExternalIDs :many
SELECT * FROM cloud_accounts WHERE provider = @provider AND external_id = ANY(@external_ids::text[]) FOR UPDATE;

-- name: SourceAccounts :many
SELECT * FROM cloud_accounts WHERE discovery_source_id = @source_id FOR UPDATE;

-- name: InsertDiscoveredAccount :one
INSERT INTO cloud_accounts (provider, external_id, name, status, connection_id, discovery_source_id)
VALUES (@provider, @external_id, @name, 'pending', @connection_id, @source_id)
ON CONFLICT (provider, external_id) DO NOTHING
RETURNING *;

-- name: SetAccountDiscovered :exec
UPDATE cloud_accounts
SET discovery_source_id = @source_id, status = @status, name = @name,
    connection_id = coalesce(connection_id, sqlc.narg(connection_id)::bigint)
WHERE id = @id;

-- name: SetDiscoveryTrail :one
UPDATE discovery_sources SET trail_uri = sqlc.narg(trail_uri), trail_account_id = sqlc.narg(trail_account_id)
WHERE id = @id
RETURNING *;

-- name: AccountTrail :one
SELECT ds.trail_uri::text AS trail_uri, ds.trail_account_id::text AS trail_account_id
FROM cloud_accounts a JOIN discovery_sources ds ON ds.id = a.discovery_source_id
WHERE a.id = @id AND ds.trail_uri IS NOT NULL;
