-- name: InsertResourceCrypto :exec
INSERT INTO resource_crypto (resource_id, kind, name, algorithm, key_bits, key_curve, parameter, usage, managed_by,
    quantum_vulnerable, policy, protocols, ciphers, pq_key_exchange)
VALUES (@resource_id, @kind, @name, sqlc.narg(algorithm), sqlc.narg(key_bits), sqlc.narg(key_curve), sqlc.narg(parameter),
    sqlc.narg(usage), sqlc.narg(managed_by), sqlc.narg(quantum_vulnerable), sqlc.narg(policy), @protocols::text[], @ciphers::text[],
    sqlc.narg(pq_key_exchange));

-- name: DeleteResourceCrypto :exec
DELETE FROM resource_crypto WHERE resource_id = @resource_id;

-- name: DeleteResourceCryptoKind :exec
DELETE FROM resource_crypto WHERE resource_id = @resource_id AND kind = @kind;
