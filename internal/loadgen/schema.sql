-- Subset of the schema that the load generator fills, without the search indexes.
CREATE TABLE normalized_types (
    id text PRIMARY KEY,
    label_es text NOT NULL,
    registered_by_provider text
);

CREATE TABLE clients (
    id bigint PRIMARY KEY,
    name text NOT NULL,
    created_at timestamptz NOT NULL
);

CREATE TABLE projects (
    id bigint PRIMARY KEY,
    client_id bigint NOT NULL,
    name text NOT NULL,
    created_at timestamptz NOT NULL
);

CREATE TABLE cloud_accounts (
    id bigint PRIMARY KEY,
    provider text NOT NULL,
    external_id text NOT NULL,
    name text NOT NULL,
    project_id bigint,
    status text NOT NULL,
    last_sync_at timestamptz,
    next_sync_at timestamptz,
    enabled_regions text[] NOT NULL
);

CREATE TABLE resources (
    id bigint PRIMARY KEY,
    account_id bigint NOT NULL,
    provider text NOT NULL,
    provider_type text NOT NULL,
    normalized_type text NOT NULL,
    native_id text NOT NULL,
    arn_or_self_link text,
    name text,
    region text NOT NULL,
    state text,
    version_product text,
    version_raw text,
    version_ecosystem text,
    version_precision int,
    version_norm int[],
    tags jsonb NOT NULL,
    attributes jsonb NOT NULL,
    content_hash bytea NOT NULL,
    first_seen_at timestamptz NOT NULL,
    created_at_provider timestamptz,
    deleted_at timestamptz,
    reconstructed bool NOT NULL,
    last_changed_at timestamptz NOT NULL
);

CREATE TABLE resource_ips (
    id bigint PRIMARY KEY,
    resource_id bigint NOT NULL,
    ip inet NOT NULL,
    kind text NOT NULL,
    valid_from timestamptz NOT NULL,
    valid_to timestamptz,
    active bool NOT NULL
);

CREATE TABLE resource_fqdns (
    id bigint PRIMARY KEY,
    resource_id bigint NOT NULL,
    fqdn text NOT NULL,
    valid_from timestamptz NOT NULL,
    valid_to timestamptz,
    active bool NOT NULL
);

CREATE TABLE images (
    id bigint PRIMARY KEY,
    digest text NOT NULL,
    registry text NOT NULL,
    repository text NOT NULL,
    os_name text,
    os_version text,
    scan_status text NOT NULL,
    scanned_at timestamptz
);

CREATE TABLE software_packages (
    id bigint PRIMARY KEY,
    ecosystem text NOT NULL,
    name text NOT NULL,
    name_display text NOT NULL
);

CREATE TABLE inventories (
    id bigint PRIMARY KEY,
    host_resource_id bigint,
    image_id bigint,
    source text NOT NULL,
    collected_at timestamptz NOT NULL,
    CHECK (num_nonnulls(host_resource_id, image_id) = 1)
);

CREATE TABLE inventory_items (
    inventory_id bigint NOT NULL,
    package_id bigint NOT NULL,
    kind text NOT NULL,
    version_raw text NOT NULL,
    version_norm int[],
    location text
);
