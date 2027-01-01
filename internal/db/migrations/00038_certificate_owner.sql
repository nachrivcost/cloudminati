-- +goose Up
-- What an agent declares about a fingerprint cannot be checked without the certificate, which it
-- never sends. verified marks the rows the instance parsed itself, from a provider; a row
-- with agent_id holds the declaration of one agent that contradicts an unverified row.
ALTER TABLE certificates ADD COLUMN verified boolean NOT NULL DEFAULT false;
ALTER TABLE certificates ADD COLUMN agent_id bigint REFERENCES agents ON DELETE CASCADE;
ALTER TABLE certificates ADD COLUMN key text NOT NULL UNIQUE
    GENERATED ALWAYS AS (sha256 || coalesce('-' || agent_id::text, '')) STORED;
ALTER TABLE certificates DROP CONSTRAINT certificates_sha256_key;
CREATE INDEX certificates_sha256 ON certificates (sha256);
CREATE INDEX certificates_agent ON certificates (agent_id) WHERE agent_id IS NOT NULL;

-- The provider resource kept what the instance parsed: it repairs a row an agent wrote first.
UPDATE certificates c SET verified = true, subject = r.attributes->>'subject', issuer = r.attributes->>'issuer',
    serial = r.attributes->>'serial', sans = ARRAY(SELECT jsonb_array_elements_text(r.attributes->'sans')),
    not_before = (r.attributes->>'not_before')::timestamptz, not_after = (r.attributes->>'not_after')::timestamptz,
    key_algorithm = r.attributes->>'key_algorithm', key_bits = (r.attributes->>'key_bits')::integer,
    key_curve = r.attributes->>'key_curve', signature_algorithm = r.attributes->>'signature_algorithm'
FROM certificate_locations l JOIN resources r ON r.id = l.resource_id
WHERE l.certificate_id = c.id AND r.attributes->>'fingerprint' = c.sha256 AND jsonb_typeof(r.attributes->'sans') = 'array'
    AND r.attributes ?& ARRAY['subject', 'issuer', 'serial', 'not_before', 'not_after', 'key_algorithm', 'signature_algorithm'];

-- An image built on a host belongs to the agent that scanned it: its id proves nothing to others.
DROP INDEX images_local_digest_key;
CREATE UNIQUE INDEX images_local_digest_key ON images (digest) WHERE registry = 'local' AND agent_id IS NULL;

-- +goose Down
DELETE FROM images WHERE registry = 'local' AND agent_id IS NOT NULL;
DROP INDEX images_local_digest_key;
CREATE UNIQUE INDEX images_local_digest_key ON images (digest) WHERE registry = 'local';
DELETE FROM certificates WHERE agent_id IS NOT NULL;
DROP INDEX certificates_agent;
DROP INDEX certificates_sha256;
ALTER TABLE certificates DROP COLUMN key;
ALTER TABLE certificates DROP COLUMN agent_id;
ALTER TABLE certificates DROP COLUMN verified;
ALTER TABLE certificates ADD CONSTRAINT certificates_sha256_key UNIQUE (sha256);
