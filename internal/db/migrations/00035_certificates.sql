-- +goose Up
-- TLS certificate inventory: one row per SHA-256 fingerprint, and where each
-- one is: a provider resource or a file or Kubernetes object reported by an agent.
CREATE TABLE certificates (
    id                  bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    sha256              text NOT NULL UNIQUE CHECK (sha256 ~ '^[0-9a-f]{64}$'),
    subject             text NOT NULL,
    issuer              text NOT NULL,
    serial              text NOT NULL,
    sans                text[] NOT NULL DEFAULT '{}',
    not_before          timestamptz NOT NULL,
    not_after           timestamptz NOT NULL,
    key_algorithm       text NOT NULL,
    key_bits            integer,
    key_curve           text,
    signature_algorithm text NOT NULL,
    self_signed         boolean NOT NULL,
    first_seen_at       timestamptz NOT NULL DEFAULT now(),
    -- Retention removes certificates left without locations once this is old enough.
    last_seen_at        timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX certificates_not_after ON certificates (not_after);
CREATE INDEX certificates_key ON certificates (key_algorithm, key_bits);
CREATE INDEX certificates_sans ON certificates USING gin (sans);
CREATE INDEX certificates_subject_trgm ON certificates USING gin (lower(subject) gin_trgm_ops);
CREATE INDEX certificates_issuer_trgm ON certificates USING gin (lower(issuer) gin_trgm_ops);

CREATE TABLE certificate_locations (
    id                  bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    -- NULL only for cert-manager Certificates read without their secret.
    certificate_id      bigint REFERENCES certificates ON DELETE CASCADE,
    resource_id         bigint REFERENCES resources ON DELETE CASCADE,
    agent_id            bigint REFERENCES agents ON DELETE CASCADE,
    source              text NOT NULL CHECK (source IN ('provider', 'host_file', 'k8s_secret', 'cert_manager')),
    path                text,
    k8s_namespace       text,
    k8s_kind            text,
    k8s_name            text,
    -- Copied from the certificate, or what cert-manager reports when there is none.
    not_after           timestamptz,
    key_algorithm       text,
    key_bits            integer,
    -- Only without a certificate: the names cert-manager asks for.
    sans                text[],
    last_seen_at        timestamptz NOT NULL DEFAULT now(),
    CHECK (num_nonnulls(resource_id, agent_id) = 1),
    CHECK ((source = 'provider') = (resource_id IS NOT NULL)),
    CHECK (certificate_id IS NOT NULL OR source = 'cert_manager')
);
CREATE UNIQUE INDEX certificate_locations_resource ON certificate_locations (resource_id) WHERE resource_id IS NOT NULL;
CREATE INDEX certificate_locations_certificate ON certificate_locations (certificate_id);
CREATE INDEX certificate_locations_agent ON certificate_locations (agent_id) WHERE agent_id IS NOT NULL;
CREATE INDEX certificate_locations_unfingerprinted ON certificate_locations (not_after) WHERE certificate_id IS NULL;

-- +goose Down
DROP TABLE certificate_locations;
DROP TABLE certificates;
