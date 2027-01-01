-- name: UpsertCertificate :one
-- The instance parsed this certificate, so it replaces what an agent may have declared before.
INSERT INTO certificates (sha256, subject, issuer, serial, sans, not_before, not_after, key_algorithm, key_bits, key_curve,
    signature_algorithm, self_signed, verified, first_seen_at, last_seen_at)
VALUES (@sha256, @subject, @issuer, @serial, @sans::text[], @not_before, @not_after, @key_algorithm, sqlc.narg(key_bits), sqlc.narg(key_curve),
    @signature_algorithm, @self_signed, true, @now, @now)
ON CONFLICT (key) DO UPDATE SET subject = EXCLUDED.subject, issuer = EXCLUDED.issuer, serial = EXCLUDED.serial, sans = EXCLUDED.sans,
    not_before = EXCLUDED.not_before, not_after = EXCLUDED.not_after, key_algorithm = EXCLUDED.key_algorithm, key_bits = EXCLUDED.key_bits,
    key_curve = EXCLUDED.key_curve, signature_algorithm = EXCLUDED.signature_algorithm, self_signed = EXCLUDED.self_signed, verified = true,
    last_seen_at = GREATEST(certificates.last_seen_at, EXCLUDED.last_seen_at)
RETURNING id;

-- name: UpsertResourceCertificateLocation :exec
INSERT INTO certificate_locations (certificate_id, resource_id, source, not_after, key_algorithm, key_bits, last_seen_at)
VALUES (@certificate_id, @resource_id, 'provider', @not_after, @key_algorithm, sqlc.narg(key_bits), @now)
ON CONFLICT (resource_id) WHERE resource_id IS NOT NULL DO UPDATE SET certificate_id = EXCLUDED.certificate_id,
    not_after = EXCLUDED.not_after, key_algorithm = EXCLUDED.key_algorithm, key_bits = EXCLUDED.key_bits, last_seen_at = EXCLUDED.last_seen_at;

-- name: DeleteResourceCertificateLocation :exec
DELETE FROM certificate_locations WHERE resource_id = @resource_id;
