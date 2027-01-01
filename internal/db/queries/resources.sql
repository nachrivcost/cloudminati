-- name: ResourceDetail :one
SELECT r.*, a.external_id AS account_external_id, a.name AS account_name, a.last_sync_at AS account_last_sync_at,
    p.id AS project_id, p.name AS project_name, c.id AS client_id, c.name AS client_name,
    s.last_success_at AS scope_last_success_at,
    coalesce((SELECT min(sr.started_at) FROM sync_runs sr WHERE sr.account_id = r.account_id AND sr.status IN ('completed', 'partial')),
        r.first_seen_at)::timestamptz AS tracking_since
FROM resources r
JOIN cloud_accounts a ON a.id = r.account_id
LEFT JOIN projects p ON p.id = a.project_id
LEFT JOIN clients c ON c.id = p.client_id
LEFT JOIN account_scopes s ON s.account_id = r.account_id AND s.region = r.scope_region AND s.collector = r.collector
WHERE r.id = @id;

-- name: ResourceIPs :many
SELECT ip, kind, valid_from, valid_to FROM resource_ips WHERE resource_id = @resource_id ORDER BY valid_to IS NOT NULL, valid_from DESC, ip;

-- name: ResourceFQDNs :many
SELECT fqdn, valid_from, valid_to FROM resource_fqdns WHERE resource_id = @resource_id ORDER BY valid_to IS NOT NULL, valid_from DESC, fqdn;

-- name: ResourceEvents :many
SELECT e.id, e.occurred_at, e.detected_at, e.change_kind, e.field, e.old_value, e.new_value, e.source, e.attribution, e.author_type,
    e.author_id, e.author_role, e.author_session, e.unknown_reason
FROM change_events e
WHERE e.resource_id = @resource_id
  AND (sqlc.narg(since)::timestamptz IS NULL OR e.occurred_at >= sqlc.narg(since))
  AND (sqlc.narg(until)::timestamptz IS NULL OR e.occurred_at < sqlc.narg(until))
UNION ALL
SELECT m.id, m.moved_at, m.moved_at, 'move', 'project', to_jsonb(fp.name), to_jsonb(tp.name), 'user', 'done', 'person',
    u.email, NULL, NULL, NULL
FROM resources r
JOIN account_moves m ON m.account_id = r.account_id AND m.moved_at >= r.first_seen_at
LEFT JOIN projects fp ON fp.id = m.from_project_id
LEFT JOIN projects tp ON tp.id = m.to_project_id
LEFT JOIN users u ON u.id = m.moved_by_user_id
WHERE r.id = @resource_id
  AND (sqlc.narg(since)::timestamptz IS NULL OR m.moved_at >= sqlc.narg(since))
  AND (sqlc.narg(until)::timestamptz IS NULL OR m.moved_at < sqlc.narg(until))
ORDER BY occurred_at DESC, change_kind, id DESC
LIMIT @lim OFFSET @skip;

-- name: CountResourceEvents :one
SELECT ((SELECT count(*) FROM change_events e
    WHERE e.resource_id = @resource_id
      AND (sqlc.narg(since)::timestamptz IS NULL OR e.occurred_at >= sqlc.narg(since))
      AND (sqlc.narg(until)::timestamptz IS NULL OR e.occurred_at < sqlc.narg(until)))
  + (SELECT count(*) FROM resources r
    JOIN account_moves m ON m.account_id = r.account_id AND m.moved_at >= r.first_seen_at
    WHERE r.id = @resource_id
      AND (sqlc.narg(since)::timestamptz IS NULL OR m.moved_at >= sqlc.narg(since))
      AND (sqlc.narg(until)::timestamptz IS NULL OR m.moved_at < sqlc.narg(until))))::bigint AS total;

-- name: ClientTypeCounts :many
SELECT p.id AS project_id, r.normalized_type, count(*)::bigint AS count
FROM resources r
JOIN cloud_accounts a ON a.id = r.account_id
JOIN projects p ON p.id = a.project_id
WHERE p.client_id = @client_id AND r.deleted_at IS NULL
GROUP BY p.id, r.normalized_type;

-- name: AccountTypeCounts :many
SELECT r.account_id, r.normalized_type, count(*)::bigint AS count
FROM resources r
JOIN cloud_accounts a ON a.id = r.account_id
JOIN projects p ON p.id = a.project_id
WHERE p.client_id = @client_id AND r.deleted_at IS NULL
GROUP BY r.account_id, r.normalized_type;

-- name: AccountResources :many
SELECT id, name, native_id, provider_type, normalized_type, region, state
FROM resources
WHERE account_id = @account_id AND deleted_at IS NULL
  AND (sqlc.narg(normalized_type)::text IS NULL OR normalized_type = sqlc.narg(normalized_type))
  AND id > @after
ORDER BY id LIMIT @lim;
