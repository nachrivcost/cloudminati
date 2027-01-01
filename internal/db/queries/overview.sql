-- Overview queries take an optional client, project or account; none means the whole instance.

-- name: OverviewAccounts :many
SELECT a.id, a.name, a.external_id, a.provider, a.status, a.last_sync_at, a.last_sync_status,
       p.id AS project_id, p.name AS project_name, c.id AS client_id, c.name AS client_name
FROM cloud_accounts a
JOIN projects p ON p.id = a.project_id
JOIN clients c ON c.id = p.client_id
WHERE (sqlc.narg(client_id)::bigint IS NULL OR c.id = sqlc.narg(client_id))
  AND (sqlc.narg(project_id)::bigint IS NULL OR p.id = sqlc.narg(project_id))
  AND (sqlc.narg(account_id)::bigint IS NULL OR a.id = sqlc.narg(account_id))
ORDER BY lower(c.name), lower(p.name), lower(a.name);

-- name: OverviewTypeCounts :many
SELECT r.account_id, r.normalized_type, count(*)::bigint AS count
FROM resources r
JOIN cloud_accounts a ON a.id = r.account_id
JOIN projects p ON p.id = a.project_id
WHERE r.deleted_at IS NULL
  AND (sqlc.narg(client_id)::bigint IS NULL OR p.client_id = sqlc.narg(client_id))
  AND (sqlc.narg(project_id)::bigint IS NULL OR p.id = sqlc.narg(project_id))
  AND (sqlc.narg(account_id)::bigint IS NULL OR a.id = sqlc.narg(account_id))
GROUP BY r.account_id, r.normalized_type;

-- name: OverviewVersions :many
SELECT r.normalized_type, coalesce(r.version_product, '')::text AS product, coalesce(r.version_ecosystem, '')::text AS ecosystem,
       r.version_raw::text AS version, count(*)::bigint AS count
FROM resources r
JOIN cloud_accounts a ON a.id = r.account_id
JOIN projects p ON p.id = a.project_id
WHERE r.deleted_at IS NULL AND r.version_raw IS NOT NULL
  AND (sqlc.narg(client_id)::bigint IS NULL OR p.client_id = sqlc.narg(client_id))
  AND (sqlc.narg(project_id)::bigint IS NULL OR p.id = sqlc.narg(project_id))
  AND (sqlc.narg(account_id)::bigint IS NULL OR a.id = sqlc.narg(account_id))
GROUP BY 1, 2, 3, 4
ORDER BY count(*) DESC, 1, 2, 4
LIMIT @lim;

-- name: OverviewChanges :many
SELECT e.id, e.occurred_at, e.change_kind, e.field, e.resource_id, r.name AS resource_name, r.native_id, r.normalized_type,
       a.id AS account_id, a.name AS account_name, e.source, e.attribution, e.author_type, e.author_id, e.author_role,
       e.author_session, e.unknown_reason
FROM change_events e
JOIN resources r ON r.id = e.resource_id
JOIN cloud_accounts a ON a.id = e.account_id
JOIN projects p ON p.id = a.project_id
WHERE e.change_kind <> 'create'
  AND (sqlc.narg(client_id)::bigint IS NULL OR p.client_id = sqlc.narg(client_id))
  AND (sqlc.narg(project_id)::bigint IS NULL OR p.id = sqlc.narg(project_id))
  AND (sqlc.narg(account_id)::bigint IS NULL OR a.id = sqlc.narg(account_id))
ORDER BY e.occurred_at DESC, e.id DESC
LIMIT @lim;

-- name: CountPendingAccounts :one
SELECT count(*)::bigint FROM cloud_accounts WHERE status = 'pending';

-- name: CountClientsAndProjects :one
SELECT (SELECT count(*) FROM clients)::bigint AS clients, (SELECT count(*) FROM projects)::bigint AS projects;

-- name: AccountTrackingSince :one
SELECT started_at FROM sync_runs WHERE account_id = @account_id AND status IN ('completed', 'partial') ORDER BY started_at LIMIT 1;
