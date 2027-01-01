-- name: RegisterKEK :exec
INSERT INTO kek_registry (id) VALUES (@id) ON CONFLICT DO NOTHING;

-- name: CredentialKEKs :many
SELECT DISTINCT kek_id FROM credentials ORDER BY kek_id;

-- name: NextCredentialID :one
SELECT nextval(pg_get_serial_sequence('credentials', 'id'))::bigint;

-- name: InsertCredential :exec
INSERT INTO credentials (id, kind, ciphertext, wrapped_dek, kek_id, created_by)
VALUES (@id, @kind, @ciphertext, @wrapped_dek, @kek_id, sqlc.narg(created_by));

-- name: GetCredential :one
SELECT * FROM credentials WHERE id = @id;

-- name: UpdateCredential :exec
UPDATE credentials SET ciphertext = @ciphertext, wrapped_dek = @wrapped_dek, kek_id = @kek_id WHERE id = @id;

-- name: RewrapCredential :exec
UPDATE credentials SET wrapped_dek = @wrapped_dek, kek_id = @kek_id WHERE id = @id;

-- name: CredentialsToRewrap :many
SELECT id, kind, wrapped_dek, kek_id FROM credentials WHERE kek_id <> @active_kek_id ORDER BY id FOR UPDATE;

-- name: DeleteCredential :exec
DELETE FROM credentials WHERE id = @id;
