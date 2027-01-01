-- +goose Up
-- One row per resource and "life"; search indexes are partial on active rows.
CREATE TABLE resources (
    id                  bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    account_id          bigint NOT NULL REFERENCES cloud_accounts ON DELETE CASCADE,
    provider            text NOT NULL,
    provider_type       text NOT NULL,
    normalized_type     text NOT NULL REFERENCES normalized_types,
    native_id           text NOT NULL,
    arn_or_self_link    text NOT NULL DEFAULT '',
    name                text NOT NULL DEFAULT '',
    region              text NOT NULL,
    collector           text NOT NULL,
    state               text NOT NULL DEFAULT '',
    version_product     text,
    version_raw         text,
    version_ecosystem   text,
    version_precision   integer,
    tags                jsonb NOT NULL DEFAULT '{}',
    attributes          jsonb NOT NULL DEFAULT '{}',
    content_hash        bytea NOT NULL,
    first_seen_at       timestamptz NOT NULL DEFAULT now(),
    created_at_provider timestamptz,
    deleted_at          timestamptz,
    reconstructed       boolean NOT NULL DEFAULT false,
    last_changed_at     timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX resources_active_key ON resources (account_id, provider_type, native_id) WHERE deleted_at IS NULL;
CREATE INDEX resources_scope ON resources (account_id, region, collector) WHERE deleted_at IS NULL;
CREATE INDEX resources_name_trgm ON resources USING gin (lower(name) gin_trgm_ops) WHERE deleted_at IS NULL;
CREATE INDEX resources_native_trgm ON resources USING gin (lower(native_id) gin_trgm_ops) WHERE deleted_at IS NULL;
CREATE INDEX resources_native ON resources (lower(native_id)) WHERE deleted_at IS NULL;
CREATE INDEX resources_type ON resources (normalized_type, provider, region) INCLUDE (account_id, name) WHERE deleted_at IS NULL;
CREATE INDEX resources_tags ON resources USING gin (tags jsonb_path_ops) WHERE deleted_at IS NULL;
CREATE INDEX resources_deleted ON resources (deleted_at) WHERE deleted_at IS NOT NULL;
CREATE INDEX resources_account_all ON resources (account_id);

-- account_id is copied from the resource, which never changes account.
CREATE TABLE resource_ips (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    resource_id bigint NOT NULL REFERENCES resources ON DELETE CASCADE,
    account_id  bigint NOT NULL REFERENCES cloud_accounts ON DELETE CASCADE,
    ip          inet NOT NULL,
    kind        text NOT NULL CHECK (kind IN ('public', 'private')),
    valid_from  timestamptz NOT NULL DEFAULT now(),
    valid_to    timestamptz,
    -- active = current period of a resource that is not deleted.
    active      boolean NOT NULL DEFAULT true
);
CREATE INDEX resource_ips_open ON resource_ips (resource_id) WHERE valid_to IS NULL;
CREATE INDEX resource_ips_ip_active ON resource_ips (ip) INCLUDE (account_id, resource_id) WHERE active;
CREATE INDEX resource_ips_cidr_active ON resource_ips USING gist (ip inet_ops) INCLUDE (account_id, resource_id) WHERE active;
CREATE INDEX resource_ips_ip_all ON resource_ips (ip);
CREATE INDEX resource_ips_cidr_all ON resource_ips USING gist (ip inet_ops);

CREATE TABLE resource_fqdns (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    resource_id bigint NOT NULL REFERENCES resources ON DELETE CASCADE,
    account_id  bigint NOT NULL REFERENCES cloud_accounts ON DELETE CASCADE,
    fqdn        text COLLATE "C" NOT NULL CHECK (fqdn = lower(fqdn)),
    valid_from  timestamptz NOT NULL DEFAULT now(),
    valid_to    timestamptz,
    active      boolean NOT NULL DEFAULT true
);
CREATE INDEX resource_fqdns_open ON resource_fqdns (resource_id) WHERE valid_to IS NULL;
CREATE INDEX resource_fqdns_fqdn_active ON resource_fqdns (fqdn) INCLUDE (account_id, resource_id) WHERE active;
CREATE INDEX resource_fqdns_reverse_active ON resource_fqdns (reverse(fqdn), id) INCLUDE (account_id, resource_id) WHERE active;
CREATE INDEX resource_fqdns_trgm_active ON resource_fqdns USING gin (fqdn gin_trgm_ops) WHERE active;
CREATE INDEX resource_fqdns_fqdn_all ON resource_fqdns (fqdn);
CREATE INDEX resource_fqdns_reverse_all ON resource_fqdns (reverse(fqdn));

-- Tags of active resources, for counting and grouping by tag from the index.
CREATE TABLE resource_tags (
    resource_id bigint NOT NULL REFERENCES resources ON DELETE CASCADE,
    account_id  bigint NOT NULL,
    key         text NOT NULL,
    value       text NOT NULL,
    PRIMARY KEY (resource_id, key)
);
CREATE INDEX resource_tags_kv ON resource_tags (key, value) INCLUDE (account_id, resource_id);

-- Last successful collection per scope, for "last sync".
CREATE TABLE account_scopes (
    account_id      bigint NOT NULL REFERENCES cloud_accounts ON DELETE CASCADE,
    region          text NOT NULL,
    collector       text NOT NULL,
    last_attempt_at timestamptz NOT NULL,
    last_success_at timestamptz,
    last_error      text,
    PRIMARY KEY (account_id, region, collector)
);

CREATE TABLE sync_runs (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    account_id    bigint NOT NULL REFERENCES cloud_accounts ON DELETE CASCADE,
    trigger       text NOT NULL CHECK (trigger IN ('scheduled', 'manual', 'first')),
    status        text NOT NULL CHECK (status IN ('queued', 'running', 'completed', 'partial', 'error', 'no_access')),
    job_id        bigint,
    queued_at     timestamptz NOT NULL DEFAULT now(),
    started_at    timestamptz,
    finished_at   timestamptz,
    scopes        jsonb NOT NULL DEFAULT '[]',
    error_summary text,
    stats         jsonb NOT NULL DEFAULT '{}'
);
CREATE INDEX sync_runs_account ON sync_runs (account_id, queued_at DESC);

-- Partitioned by month; the worker creates the partitions ahead of time.
CREATE TABLE change_events (
    id              bigint GENERATED ALWAYS AS IDENTITY,
    resource_id     bigint NOT NULL REFERENCES resources ON DELETE CASCADE,
    account_id      bigint NOT NULL,
    occurred_at     timestamptz NOT NULL,
    detected_at     timestamptz NOT NULL DEFAULT now(),
    change_kind     text NOT NULL CHECK (change_kind IN ('create', 'delete', 'rename', 'tags', 'state', 'size', 'version', 'network', 'other')),
    field           text,
    old_value       jsonb,
    new_value       jsonb,
    source          text NOT NULL CHECK (source IN ('diff', 'audit', 'diff+audit', 'reconstructed')),
    author_type     text CHECK (author_type IN ('person', 'machine', 'provider_service', 'unknown')),
    author_id       text,
    author_role     text,
    author_session  text,
    author_raw_type text,
    unknown_reason  text,
    audit_event_ref text,
    PRIMARY KEY (id, occurred_at)
) PARTITION BY RANGE (occurred_at);
CREATE TABLE change_events_default PARTITION OF change_events DEFAULT;
CREATE INDEX change_events_resource ON change_events (resource_id, occurred_at);
CREATE INDEX change_events_account ON change_events (account_id, occurred_at);
