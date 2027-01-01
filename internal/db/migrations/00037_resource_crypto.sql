-- +goose Up
-- Cryptographic inventory: the key of a crypto_key resource or the TLS settings
-- of each listener or proxy of a load balancer or CDN, as the core normalized them.
CREATE TABLE resource_crypto (
    id                 bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    resource_id        bigint NOT NULL REFERENCES resources ON DELETE CASCADE,
    kind               text NOT NULL CHECK (kind IN ('key', 'tls')),
    name               text NOT NULL,
    algorithm          text,
    key_bits           integer,
    key_curve          text,
    parameter          text,
    usage              text,
    managed_by         text,
    -- NULL for an unknown algorithm.
    quantum_vulnerable boolean,
    policy             text,
    protocols          text[] NOT NULL DEFAULT '{}',
    ciphers            text[] NOT NULL DEFAULT '{}',
    pq_key_exchange    boolean,
    CHECK ((kind = 'key') = (algorithm IS NOT NULL))
);
CREATE INDEX resource_crypto_resource ON resource_crypto (resource_id);
CREATE INDEX resource_crypto_key ON resource_crypto (algorithm, key_bits) WHERE kind = 'key';
CREATE INDEX resource_crypto_protocols ON resource_crypto USING gin (protocols) WHERE kind = 'tls';

-- +goose Down
DROP TABLE resource_crypto;
