-- name: CreateClient :one
INSERT INTO clients (name) VALUES (@name) RETURNING *;

-- name: GetClient :one
SELECT * FROM clients WHERE id = @id;

-- name: ListClients :many
SELECT * FROM clients ORDER BY lower(name);

-- name: RenameClient :one
UPDATE clients SET name = @name WHERE id = @id RETURNING *;

-- name: DeleteClient :execrows
DELETE FROM clients WHERE id = @id;

-- name: CreateProject :one
INSERT INTO projects (client_id, name) VALUES (@client_id, @name) RETURNING *;

-- name: GetProject :one
SELECT * FROM projects WHERE id = @id;

-- name: ListProjects :many
SELECT * FROM projects WHERE client_id = @client_id ORDER BY lower(name);

-- name: RenameProject :one
UPDATE projects SET name = @name WHERE id = @id RETURNING *;

-- name: DeleteProject :execrows
DELETE FROM projects WHERE id = @id;

-- name: CreateAccount :one
INSERT INTO cloud_accounts (provider, external_id, name, project_id, role_arn, status, connection_id)
VALUES (@provider, @external_id, @name, sqlc.narg(project_id), sqlc.narg(role_arn), @status, sqlc.narg(connection_id))
RETURNING *;

-- name: GetAccount :one
SELECT * FROM cloud_accounts WHERE id = @id;

-- name: GetAccountForUpdate :one
SELECT * FROM cloud_accounts WHERE id = @id FOR UPDATE;

-- name: ListAccounts :many
SELECT * FROM cloud_accounts
WHERE (sqlc.narg(project_id)::bigint IS NULL OR project_id = sqlc.narg(project_id))
  AND (sqlc.narg(status)::text IS NULL OR status = sqlc.narg(status))
  AND (sqlc.narg(provider)::text IS NULL OR provider = sqlc.narg(provider))
ORDER BY provider, external_id;

-- name: UpdateAccount :one
UPDATE cloud_accounts SET name = @name, role_arn = sqlc.narg(role_arn) WHERE id = @id RETURNING *;

-- name: SetAccountProject :one
UPDATE cloud_accounts SET project_id = sqlc.narg(project_id), status = @status WHERE id = @id RETURNING *;

-- name: SetAccountStatus :one
UPDATE cloud_accounts SET status = @status WHERE id = @id RETURNING *;

-- name: DeleteAccount :execrows
DELETE FROM cloud_accounts WHERE id = @id;

-- name: InsertAccountMove :exec
INSERT INTO account_moves (account_id, from_project_id, to_project_id, moved_by_user_id)
VALUES (@account_id, sqlc.narg(from_project_id), sqlc.narg(to_project_id), sqlc.narg(moved_by_user_id));

-- name: ListAccountMoves :many
SELECT m.*, fp.name AS from_project, tp.name AS to_project, u.email AS moved_by
FROM account_moves m
LEFT JOIN projects fp ON fp.id = m.from_project_id
LEFT JOIN projects tp ON tp.id = m.to_project_id
LEFT JOIN users u ON u.id = m.moved_by_user_id
WHERE m.account_id = @account_id
ORDER BY m.moved_at, m.id;

-- name: CountProjectAccounts :one
SELECT count(*) FROM cloud_accounts WHERE project_id = @project_id;

-- name: CountClientProjects :one
SELECT count(*) FROM projects WHERE client_id = @client_id;

-- name: ListAllProjects :many
SELECT p.id, p.name, p.client_id, c.name AS client_name FROM projects p JOIN clients c ON c.id = p.client_id
ORDER BY lower(c.name), lower(p.name);

-- name: AccountByExternalID :one
SELECT * FROM cloud_accounts WHERE provider = @provider AND external_id = @external_id;
