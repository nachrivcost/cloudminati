-- name: ScopeResources :many
SELECT id, provider_type, native_id, content_hash FROM resources
WHERE account_id = @account_id AND scope_region = @scope_region AND collector = @collector AND deleted_at IS NULL;

-- name: GetResource :one
SELECT * FROM resources WHERE id = @id;

-- name: InsertResource :one
INSERT INTO resources (account_id, provider, provider_type, normalized_type, native_id, arn_or_self_link, name, region,
    scope_region, collector, state, version_product, version_raw, version_ecosystem, version_precision, version_norm, tags, attributes,
    content_hash, first_seen_at, created_at_provider, last_changed_at)
VALUES (@account_id, @provider, @provider_type, @normalized_type, @native_id, @arn_or_self_link, @name, @region,
    @scope_region, @collector, @state, sqlc.narg(version_product), sqlc.narg(version_raw), sqlc.narg(version_ecosystem),
    sqlc.narg(version_precision), sqlc.narg(version_norm)::int[], @tags, @attributes, @content_hash, @now::timestamptz,
    sqlc.narg(created_at_provider), @now::timestamptz)
RETURNING id;

-- name: UpdateResource :exec
UPDATE resources SET arn_or_self_link = @arn_or_self_link, name = @name, state = @state,
    version_product = sqlc.narg(version_product), version_raw = sqlc.narg(version_raw),
    version_ecosystem = sqlc.narg(version_ecosystem), version_precision = sqlc.narg(version_precision),
    version_norm = sqlc.narg(version_norm)::int[], tags = @tags, attributes = @attributes, content_hash = @content_hash,
    created_at_provider = coalesce(sqlc.narg(created_at_provider), created_at_provider),
    last_changed_at = CASE WHEN @changed::boolean THEN @now::timestamptz ELSE last_changed_at END
WHERE id = @id;

-- name: MarkResourceDeleted :exec
UPDATE resources SET deleted_at = @now::timestamptz WHERE id = @id;

-- name: OpenIPs :many
SELECT id, ip, kind FROM resource_ips WHERE resource_id = @resource_id AND valid_to IS NULL;

-- name: CloseIP :exec
UPDATE resource_ips SET valid_to = @now::timestamptz, active = false WHERE id = @id;

-- name: InsertIP :exec
INSERT INTO resource_ips (resource_id, account_id, ip, kind, valid_from) VALUES (@resource_id, @account_id, @ip, @kind, @now::timestamptz);

-- name: CloseResourceIPs :exec
UPDATE resource_ips SET valid_to = @now::timestamptz, active = false WHERE resource_id = @resource_id AND valid_to IS NULL;

-- name: OpenFQDNs :many
SELECT id, fqdn FROM resource_fqdns WHERE resource_id = @resource_id AND valid_to IS NULL;

-- name: CloseFQDN :exec
UPDATE resource_fqdns SET valid_to = @now::timestamptz, active = false WHERE id = @id;

-- name: InsertFQDN :exec
INSERT INTO resource_fqdns (resource_id, account_id, fqdn, valid_from) VALUES (@resource_id, @account_id, @fqdn, @now::timestamptz);

-- name: CloseResourceFQDNs :exec
UPDATE resource_fqdns SET valid_to = @now::timestamptz, active = false WHERE resource_id = @resource_id AND valid_to IS NULL;

-- name: DeleteResourceTags :exec
DELETE FROM resource_tags WHERE resource_id = @resource_id;

-- name: InsertResourceTags :exec
INSERT INTO resource_tags (resource_id, account_id, key, value)
SELECT @resource_id, @account_id, unnest(@keys::text[]), unnest(@tag_values::text[]);

-- name: InsertChangeEvent :exec
INSERT INTO change_events (resource_id, account_id, occurred_at, detected_at, change_kind, field, old_value, new_value, source, attribution)
VALUES (@resource_id, @account_id, @now::timestamptz, @now::timestamptz, @change_kind, sqlc.narg(field), sqlc.narg(old_value), sqlc.narg(new_value), 'diff', @attribution);

-- name: ScopeLastSuccess :one
SELECT last_success_at FROM account_scopes WHERE account_id = @account_id AND region = @region AND collector = @collector;

-- name: UpsertAccountScope :exec
INSERT INTO account_scopes (account_id, region, collector, last_attempt_at, last_success_at, last_error)
VALUES (@account_id, @region, @collector, @now::timestamptz, sqlc.narg(last_success_at), sqlc.narg(last_error))
ON CONFLICT (account_id, region, collector) DO UPDATE SET last_attempt_at = EXCLUDED.last_attempt_at,
    last_success_at = coalesce(EXCLUDED.last_success_at, account_scopes.last_success_at), last_error = EXCLUDED.last_error;

-- name: CreateSyncRun :one
INSERT INTO sync_runs (account_id, trigger, status, job_id) VALUES (@account_id, @trigger, 'queued', sqlc.narg(job_id)) RETURNING *;

-- name: SetSyncRunJob :exec
UPDATE sync_runs SET job_id = @job_id WHERE id = @id;

-- name: SyncRunByJob :one
SELECT * FROM sync_runs WHERE job_id = @job_id ORDER BY id DESC LIMIT 1;

-- name: GetSyncRun :one
SELECT * FROM sync_runs WHERE id = @id;

-- name: ListSyncRuns :many
SELECT * FROM sync_runs WHERE account_id = @account_id ORDER BY queued_at DESC, id DESC LIMIT @lim;

-- name: StartSyncRun :exec
UPDATE sync_runs SET status = 'running', started_at = @now::timestamptz WHERE id = @id;

-- name: FinishSyncRun :exec
UPDATE sync_runs SET status = @status, finished_at = @now::timestamptz, scopes = @scopes, error_summary = sqlc.narg(error_summary), stats = @stats
WHERE id = @id;

-- name: SetAccountSyncResult :exec
UPDATE cloud_accounts SET last_sync_status = @status,
    last_sync_at = CASE WHEN @fresh::boolean THEN @now::timestamptz ELSE last_sync_at END,
    status = CASE WHEN status IN ('active', 'no_access') THEN @account_status ELSE status END,
    enabled_regions = CASE WHEN cardinality(@regions::text[]) > 0 THEN @regions::text[] ELSE enabled_regions END
WHERE id = @id;
