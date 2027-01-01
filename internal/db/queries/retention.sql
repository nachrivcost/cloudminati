-- name: PutSetting :exec
INSERT INTO settings (key, value) VALUES (@key, @value) ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value;

-- name: DeleteExpiredResources :execrows
DELETE FROM resources WHERE id IN (
    SELECT id FROM resources WHERE deleted_at < @before::timestamptz ORDER BY deleted_at LIMIT @lim);

-- name: DeleteExpiredChangeEvents :execrows
DELETE FROM change_events WHERE (id, occurred_at) IN (
    SELECT id, occurred_at FROM change_events WHERE occurred_at < @before::timestamptz ORDER BY occurred_at LIMIT @lim);

-- name: DeleteDeletedResource :execrows
DELETE FROM resources WHERE id = @id AND deleted_at IS NOT NULL;

-- name: DeleteOrphanCertificates :execrows
DELETE FROM certificates WHERE id IN (
    SELECT c.id FROM certificates c WHERE c.last_seen_at < @before::timestamptz
        AND NOT EXISTS (SELECT 1 FROM certificate_locations l WHERE l.certificate_id = c.id)
    LIMIT @lim);
