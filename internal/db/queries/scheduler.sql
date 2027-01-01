-- name: AccountsWithoutSchedule :many
SELECT id FROM cloud_accounts WHERE status = 'active' AND project_id IS NOT NULL AND next_sync_at IS NULL;

-- name: SetNextSync :exec
UPDATE cloud_accounts SET next_sync_at = @next_at::timestamptz WHERE id = @id;

-- name: DueAccounts :many
SELECT id, next_sync_at FROM cloud_accounts
WHERE status = 'active' AND project_id IS NOT NULL AND next_sync_at <= @now::timestamptz
ORDER BY next_sync_at
LIMIT @lim;

-- name: SyncHealth :one
SELECT
    count(*)::bigint AS active_accounts,
    coalesce(min(coalesce(last_sync_at, created_at)), @now::timestamptz)::timestamptz AS oldest_sync,
    count(*) FILTER (WHERE coalesce(last_sync_at, created_at) < @overdue_before::timestamptz)::bigint AS overdue_accounts
FROM cloud_accounts WHERE project_id IS NOT NULL AND status = 'active';
