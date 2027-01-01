-- name: AuditCursors :many
SELECT source, cursor_time, cursor_token FROM collection_cursors WHERE account_id = @account_id ORDER BY source;

-- name: UpsertAuditCursor :exec
INSERT INTO collection_cursors (account_id, source, cursor_time, cursor_token, updated_at)
VALUES (@account_id, @source, @cursor_time::timestamptz, @cursor_token, @now::timestamptz)
ON CONFLICT (account_id, source) DO UPDATE SET cursor_time = excluded.cursor_time, cursor_token = excluded.cursor_token,
    updated_at = excluded.updated_at;

-- name: InsertAuditEvent :execrows
INSERT INTO audit_events (account_id, provider, event_id, occurred_at, event_name, region, resource_refs, principal, raw, fetched_at)
VALUES (@account_id, @provider, @event_id, @occurred_at::timestamptz, @event_name, @region, @resource_refs::text[], @principal, sqlc.narg(raw), @now::timestamptz)
ON CONFLICT (provider, event_id) DO NOTHING;

-- name: SetAccountAudit :exec
UPDATE cloud_accounts SET audit_status = @status, audit_error = sqlc.narg(error), audit_checked_at = @now::timestamptz WHERE id = @id;

-- name: PurgeAuditEvents :execrows
DELETE FROM audit_events WHERE occurred_at < @before::timestamptz;

-- window_from is the start of the previous finished sync: the change happened after it.
-- name: PendingChanges :many
SELECT ce.id, ce.occurred_at, ce.detected_at, ce.change_kind, r.provider_type, r.native_id, r.arn_or_self_link, r.name, r.region,
    coalesce((SELECT s.started_at FROM sync_runs s
              WHERE s.account_id = ce.account_id AND s.finished_at < ce.detected_at AND s.status IN ('completed', 'partial')
              ORDER BY s.finished_at DESC LIMIT 1), ce.detected_at - interval '90 days')::timestamptz AS window_from
FROM change_events ce
JOIN resources r ON r.id = ce.resource_id
WHERE ce.account_id = @account_id AND ce.attribution = 'pending'
ORDER BY ce.detected_at, ce.id
LIMIT @lim;

-- name: MatchingAuditEvents :many
SELECT id, event_id, occurred_at, event_name, principal FROM audit_events
WHERE account_id = @account_id AND occurred_at > @since::timestamptz AND occurred_at <= @until::timestamptz
  AND event_name = ANY(@names::text[]) AND resource_refs && @refs::text[]
  AND (region = '' OR @region::text = 'global' OR region = @region::text)
ORDER BY occurred_at DESC, id DESC;

-- name: AttributeChange :exec
UPDATE change_events SET attribution = 'done', source = @source, occurred_at = @new_occurred_at::timestamptz,
    author_type = @author_type, author_id = sqlc.narg(author_id), author_role = sqlc.narg(author_role),
    author_session = sqlc.narg(author_session), author_raw_type = sqlc.narg(author_raw_type),
    unknown_reason = sqlc.narg(unknown_reason), audit_event_ref = sqlc.narg(audit_event_ref)
WHERE id = @id AND occurred_at = @occurred_at::timestamptz;

-- name: MarkAuditEventsCorrelated :exec
UPDATE audit_events SET correlated = true WHERE id = ANY(@ids::bigint[]);

-- name: UncorrelatedAuditEvents :many
SELECT id, event_id, occurred_at, event_name, region, resource_refs, principal FROM audit_events
WHERE account_id = @account_id AND NOT correlated AND occurred_at < @before::timestamptz
ORDER BY occurred_at, id
LIMIT @lim;

-- A resource the event names that existed when it happened. The name counts only if it is part of the
-- identifier: the Name tag of EC2 can hold the id of another resource.
-- name: ResourcesByRefs :many
SELECT id, provider_type FROM resources
WHERE account_id = @account_id AND provider_type = ANY(@types::text[])
  AND (native_id = ANY(@refs::text[]) OR arn_or_self_link = ANY(@refs::text[])
    OR (name = ANY(@refs::text[]) AND name = ANY(regexp_split_to_array(native_id || '/' || arn_or_self_link, '[/:]'))))
  AND (@region::text = '' OR region = @region::text OR region = 'global')
  AND first_seen_at <= @seen_before::timestamptz AND (deleted_at IS NULL OR deleted_at >= @at::timestamptz)
ORDER BY id;

-- name: InsertAuditChange :exec
INSERT INTO change_events (resource_id, account_id, occurred_at, detected_at, change_kind, source, attribution,
    author_type, author_id, author_role, author_session, author_raw_type, unknown_reason, audit_event_ref)
VALUES (@resource_id, @account_id, @occurred_at::timestamptz, @now::timestamptz, @change_kind, 'audit', 'done',
    @author_type, sqlc.narg(author_id), sqlc.narg(author_role), sqlc.narg(author_session), sqlc.narg(author_raw_type),
    sqlc.narg(unknown_reason), @audit_event_ref);

-- name: AuditEventsByID :many
SELECT id, event_id, occurred_at, event_name, region, resource_refs, principal, raw FROM audit_events
WHERE id = ANY(@ids::bigint[])
ORDER BY occurred_at, id;

-- Creation events that may have created a resource deleted at @until, newest first.
-- name: ReconstructionCreates :many
SELECT id, event_id, occurred_at, event_name, region, resource_refs, principal, raw FROM audit_events
WHERE account_id = @account_id AND event_name = ANY(@names::text[]) AND resource_refs && @refs::text[]
  AND occurred_at >= @since::timestamptz AND occurred_at <= @until::timestamptz
ORDER BY occurred_at DESC, id DESC
LIMIT 20;

-- name: InsertReconstructedResource :one
INSERT INTO resources (account_id, provider, provider_type, normalized_type, native_id, arn_or_self_link, name, region,
    scope_region, collector, state, version_product, version_raw, version_ecosystem, version_precision, version_norm, tags, attributes,
    content_hash, first_seen_at, created_at_provider, deleted_at, reconstructed, last_changed_at)
VALUES (@account_id, @provider, @provider_type, @normalized_type, @native_id, @arn_or_self_link, @name, @region,
    @region, 'audit', @state, sqlc.narg(version_product), sqlc.narg(version_raw), sqlc.narg(version_ecosystem),
    sqlc.narg(version_precision), sqlc.narg(version_norm)::int[], @tags, @attributes, @content_hash, @first_seen_at::timestamptz, sqlc.narg(created_at_provider),
    @deleted_at::timestamptz, true, @deleted_at::timestamptz)
RETURNING id;

-- name: InsertClosedIP :exec
INSERT INTO resource_ips (resource_id, account_id, ip, kind, valid_from, valid_to, active)
VALUES (@resource_id, @account_id, @ip, @kind, @valid_from::timestamptz, @valid_to::timestamptz, false);

-- name: InsertClosedFQDN :exec
INSERT INTO resource_fqdns (resource_id, account_id, fqdn, valid_from, valid_to, active)
VALUES (@resource_id, @account_id, @fqdn, @valid_from::timestamptz, @valid_to::timestamptz, false);

-- name: InsertReconstructedChange :exec
INSERT INTO change_events (resource_id, account_id, occurred_at, detected_at, change_kind, new_value, source, attribution,
    author_type, author_id, author_role, author_session, author_raw_type, unknown_reason, audit_event_ref)
VALUES (@resource_id, @account_id, @occurred_at::timestamptz, @now::timestamptz, @change_kind, sqlc.narg(new_value), 'reconstructed', 'done',
    @author_type, sqlc.narg(author_id), sqlc.narg(author_role), sqlc.narg(author_session), sqlc.narg(author_raw_type),
    sqlc.narg(unknown_reason), @audit_event_ref);
