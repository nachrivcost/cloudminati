-- +goose Up
CREATE TABLE settings (
    key   text PRIMARY KEY,
    value jsonb NOT NULL
);

CREATE TABLE cloud_connections (
    id                bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    provider          text NOT NULL,
    name              text NOT NULL CHECK (btrim(name) <> ''),
    credential_mode   text NOT NULL CHECK (credential_mode IN ('ambient', 'access_key', 'sa_key', 'wif_config')),
    credential_id     bigint REFERENCES credentials ON DELETE RESTRICT,
    default_role_name text,
    created_at        timestamptz NOT NULL DEFAULT now(),
    CHECK ((credential_mode = 'ambient') = (credential_id IS NULL))
);
CREATE UNIQUE INDEX cloud_connections_name_key ON cloud_connections (lower(name));

ALTER TABLE cloud_accounts
    ADD CONSTRAINT cloud_accounts_connection_fk FOREIGN KEY (connection_id) REFERENCES cloud_connections ON DELETE RESTRICT;
CREATE INDEX cloud_accounts_connection ON cloud_accounts (connection_id);
