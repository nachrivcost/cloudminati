-- +goose Up
CREATE TABLE discovery_sources (
    id               bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    provider         text NOT NULL,
    kind             text NOT NULL CHECK (kind IN ('aws_org', 'gcp_org', 'gcp_folder', 'synthetic_org')),
    -- The management or delegated administrator account (AWS), or the organization or folder (GCP).
    external_id      text NOT NULL CHECK (btrim(external_id) <> ''),
    name             text NOT NULL CHECK (btrim(name) <> ''),
    connection_id    bigint NOT NULL REFERENCES cloud_connections ON DELETE RESTRICT,
    role_arn         text,
    interval_seconds integer NOT NULL DEFAULT 21600 CHECK (interval_seconds >= 300),
    next_run_at      timestamptz,
    last_run_at      timestamptz,
    last_status      text CHECK (last_status IN ('ok', 'failed')),
    last_error       text,
    last_found       integer,
    created_at       timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX discovery_sources_key ON discovery_sources (provider, kind, external_id);

ALTER TABLE cloud_accounts
    ADD CONSTRAINT cloud_accounts_discovery_source_fk FOREIGN KEY (discovery_source_id) REFERENCES discovery_sources ON DELETE SET NULL;
CREATE INDEX cloud_accounts_discovery_source ON cloud_accounts (discovery_source_id);

-- +goose Down
DROP INDEX cloud_accounts_discovery_source;
ALTER TABLE cloud_accounts DROP CONSTRAINT cloud_accounts_discovery_source_fk;
DROP TABLE discovery_sources;
