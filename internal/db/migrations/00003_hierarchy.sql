-- +goose Up
CREATE TABLE clients (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name       text NOT NULL CHECK (btrim(name) <> ''),
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX clients_name_key ON clients (lower(name));

CREATE TABLE projects (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    client_id  bigint NOT NULL REFERENCES clients ON DELETE RESTRICT,
    name       text NOT NULL CHECK (btrim(name) <> ''),
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX projects_client_name_key ON projects (client_id, lower(name));

CREATE TABLE cloud_accounts (
    id                  bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    provider            text NOT NULL,
    external_id         text NOT NULL CHECK (btrim(external_id) <> ''),
    name                text NOT NULL,
    project_id          bigint REFERENCES projects ON DELETE RESTRICT,
    connection_id       bigint,
    role_arn            text,
    status              text NOT NULL CHECK (status IN ('pending', 'active', 'no_access', 'removed_from_org', 'disabled')),
    discovery_source_id bigint,
    last_sync_at        timestamptz,
    last_sync_status    text,
    next_sync_at        timestamptz,
    enabled_regions     text[] NOT NULL DEFAULT '{}',
    created_at          timestamptz NOT NULL DEFAULT now(),
    -- An account without a project is pending, and only then.
    CHECK ((project_id IS NULL) = (status = 'pending'))
);
-- One account, one project.
CREATE UNIQUE INDEX cloud_accounts_provider_external_key ON cloud_accounts (provider, external_id);
CREATE INDEX cloud_accounts_project ON cloud_accounts (project_id);
CREATE INDEX cloud_accounts_next_sync ON cloud_accounts (next_sync_at) WHERE status = 'active';

CREATE TABLE account_moves (
    id               bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    account_id       bigint NOT NULL REFERENCES cloud_accounts ON DELETE CASCADE,
    from_project_id  bigint REFERENCES projects ON DELETE SET NULL,
    to_project_id    bigint REFERENCES projects ON DELETE SET NULL,
    moved_at         timestamptz NOT NULL DEFAULT now(),
    moved_by_user_id bigint
);
CREATE INDEX account_moves_account ON account_moves (account_id, moved_at);

