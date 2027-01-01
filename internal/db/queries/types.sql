-- name: UpsertNormalizedType :exec
INSERT INTO normalized_types (id, label_es, registered_by_provider)
VALUES (@id, @label_es, sqlc.narg(registered_by_provider))
ON CONFLICT (id) DO UPDATE SET label_es = EXCLUDED.label_es, registered_by_provider = EXCLUDED.registered_by_provider;

-- name: ListNormalizedTypes :many
SELECT * FROM normalized_types ORDER BY id;
