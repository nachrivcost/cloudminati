-- +goose Up
-- Credentials of third-party registries per host: public ones to avoid pull
-- limits, private ones to pull at all. The secret is encrypted in credentials.
CREATE TABLE registry_credentials (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    host          text NOT NULL UNIQUE CHECK (host = lower(host) AND btrim(host) <> ''),
    username      text NOT NULL,
    credential_id bigint NOT NULL REFERENCES credentials ON DELETE RESTRICT,
    created_by    bigint REFERENCES users ON DELETE SET NULL,
    created_at    timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE registry_credentials;
