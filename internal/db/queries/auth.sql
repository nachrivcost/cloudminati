-- name: CountUsers :one
SELECT count(*) FROM users;

-- name: CountActiveAdmins :one
SELECT count(*) FROM users WHERE role = 'admin' AND NOT disabled;

-- name: CreateUser :one
INSERT INTO users (email, display_name, role, auth_source, password_hash)
VALUES (@email, @display_name, @role, @auth_source, sqlc.narg(password_hash))
RETURNING *;

-- name: GetUser :one
SELECT * FROM users WHERE id = @id;

-- name: GetUserByEmail :one
SELECT * FROM users WHERE email = @email;

-- name: ListUsers :many
SELECT * FROM users ORDER BY email;

-- name: UpdateUser :one
UPDATE users SET display_name = @display_name, role = @role, disabled = @disabled WHERE id = @id RETURNING *;

-- name: SetPassword :exec
UPDATE users SET password_hash = @password_hash, failed_logins = 0, locked_until = NULL WHERE id = @id;

-- name: ReserveLoginAttempt :one
-- Counts an attempt before its password is checked, so parallel ones cannot outrun the lock; no
-- row means the user is locked.
UPDATE users SET failed_logins = failed_logins + 1,
    locked_until = CASE WHEN failed_logins + 1 >= sqlc.arg(lock_after)::int
        THEN sqlc.arg(now)::timestamptz + make_interval(secs => LEAST(60 * (1 << LEAST(failed_logins + 1 - sqlc.arg(lock_after)::int, 10)), sqlc.arg(max_lock_seconds)::int)) END
WHERE id = sqlc.arg(id) AND (locked_until IS NULL OR locked_until <= sqlc.arg(now)::timestamptz)
RETURNING failed_logins;

-- name: ReplacePassword :execrows
-- No row when the password changed, or the user was disabled, after the old one was checked.
UPDATE users SET password_hash = @password_hash, failed_logins = 0, locked_until = NULL
WHERE id = @id AND password_hash = @old_hash::text AND NOT disabled;

-- name: RecordLoginSuccess :execrows
-- No row when the password changed, or the user was disabled, after the login checked it.
UPDATE users SET failed_logins = 0, locked_until = NULL, last_login_at = now()
WHERE id = @id AND password_hash = @checked_hash::text AND NOT disabled;

-- name: LockUser :one
-- Orders what gives access to a user with what revokes it.
SELECT id FROM users WHERE id = @id FOR UPDATE;

-- name: CreateSession :exec
INSERT INTO sessions (token_hash, user_id, expires_at) VALUES (@token_hash, @user_id, @expires_at);

-- name: GetSession :one
SELECT s.token_hash, s.expires_at, s.last_seen_at, sqlc.embed(u)
FROM sessions s JOIN users u ON u.id = s.user_id
WHERE s.token_hash = @token_hash;

-- name: SessionExists :one
SELECT EXISTS (SELECT FROM sessions WHERE token_hash = @token_hash AND user_id = @user_id);

-- name: TouchSession :exec
UPDATE sessions SET last_seen_at = now() WHERE token_hash = @token_hash;

-- name: DeleteSession :exec
DELETE FROM sessions WHERE token_hash = @token_hash;

-- name: DeleteUserSessions :exec
DELETE FROM sessions WHERE user_id = @user_id;

-- name: DeleteExpiredSessions :execrows
DELETE FROM sessions WHERE expires_at < now() OR last_seen_at < @idle_before;

-- name: AddSetupToken :exec
-- Each web replica logs its own token; any of them works for a day.
WITH expired AS (DELETE FROM setup_tokens WHERE created_at < now() - interval '24 hours')
INSERT INTO setup_tokens (token_hash) VALUES (@token_hash);

-- name: ConsumeSetupToken :execrows
DELETE FROM setup_tokens WHERE token_hash = @token_hash AND created_at >= now() - interval '24 hours';

-- name: DeleteOtherSessions :exec
DELETE FROM sessions WHERE user_id = @user_id AND token_hash <> @keep_token_hash;

-- name: GetUserByOIDC :one
SELECT * FROM users WHERE oidc_issuer = @issuer AND oidc_subject = @subject;

-- name: CreateOIDCUser :one
INSERT INTO users (email, display_name, role, auth_source, oidc_issuer, oidc_subject, last_login_at)
VALUES (@email, @display_name, @role, 'oidc', @issuer, @subject, now())
RETURNING *;

-- name: UpdateOIDCUser :one
UPDATE users SET email = @email, display_name = @display_name, role = @role, last_login_at = now()
WHERE id = @id RETURNING *;

-- name: CreateAPIToken :one
INSERT INTO api_tokens (user_id, name, token_hash, expires_at) VALUES (@user_id, @name, @token_hash, @expires_at)
RETURNING id, user_id, name, created_at, expires_at, last_used_at;

-- name: GetAPIToken :one
SELECT t.id, t.expires_at, t.last_used_at, sqlc.embed(u)
FROM api_tokens t JOIN users u ON u.id = t.user_id
WHERE t.token_hash = @token_hash;

-- name: TouchAPIToken :exec
UPDATE api_tokens SET last_used_at = now() WHERE id = @id;

-- name: DeleteUserAPITokens :exec
DELETE FROM api_tokens WHERE user_id = @user_id;

-- name: ListAPITokens :many
SELECT id, user_id, name, created_at, expires_at, last_used_at FROM api_tokens WHERE user_id = @user_id ORDER BY created_at DESC, id DESC;

-- name: CountAPITokens :one
SELECT count(*) FROM api_tokens WHERE user_id = @user_id;

-- name: DeleteAPIToken :execrows
DELETE FROM api_tokens WHERE id = @id AND user_id = @user_id;

-- name: DeleteExpiredAPITokens :execrows
DELETE FROM api_tokens WHERE expires_at < now();
