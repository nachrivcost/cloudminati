-- name: GetSetting :one
SELECT value FROM settings WHERE key = @key;

-- name: InsertSettingIfAbsent :exec
INSERT INTO settings (key, value) VALUES (@key, @value) ON CONFLICT DO NOTHING;

-- name: CreateConnection :one
INSERT INTO cloud_connections (provider, name, credential_mode, credential_id, default_role_name)
VALUES (@provider, @name, @credential_mode, sqlc.narg(credential_id), sqlc.narg(default_role_name))
RETURNING *;

-- name: GetConnection :one
SELECT * FROM cloud_connections WHERE id = @id;

-- name: ListConnections :many
SELECT * FROM cloud_connections ORDER BY provider, lower(name);

-- name: UpdateConnection :one
UPDATE cloud_connections SET name = @name, default_role_name = sqlc.narg(default_role_name) WHERE id = @id RETURNING *;

-- name: DeleteConnection :execrows
DELETE FROM cloud_connections WHERE id = @id;

-- An account without a connection uses the only one of its provider.
-- name: CountConnectionAccounts :one
SELECT count(*) FROM cloud_accounts a JOIN cloud_connections c ON c.id = @id
WHERE a.connection_id = c.id OR (a.connection_id IS NULL AND a.provider = c.provider
    AND NOT EXISTS (SELECT 1 FROM cloud_connections o WHERE o.provider = c.provider AND o.id <> c.id));

-- name: LinkImplicitAccounts :exec
UPDATE cloud_accounts a SET connection_id = c.id FROM cloud_connections c
WHERE c.provider = @provider AND a.provider = c.provider AND a.connection_id IS NULL
    AND NOT EXISTS (SELECT 1 FROM cloud_connections o WHERE o.provider = c.provider AND o.id <> c.id);

-- name: SetAccountConnection :one
UPDATE cloud_accounts SET connection_id = sqlc.narg(connection_id) WHERE id = @id RETURNING *;
