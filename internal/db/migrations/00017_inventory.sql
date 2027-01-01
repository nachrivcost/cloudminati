-- +goose Up
-- Internal inventory. Only the current state is kept; rows
-- hanging from a resource go with it (retention).

-- An image is its digest: one scan per digest whatever the tag or the user.
CREATE TABLE images (
    id              bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    digest          text NOT NULL UNIQUE,
    registry        text NOT NULL,
    repository      text NOT NULL,
    os_name         text,
    os_version      text,
    scan_status     text NOT NULL DEFAULT 'pending' CHECK (scan_status IN ('pending', 'scanning', 'scanned', 'scan_failed', 'inaccessible')),
    scan_reason     text,
    scanned_at      timestamptz,
    scanner_version text,
    created_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX images_pending ON images (created_at) WHERE scan_status = 'pending';

-- Tags seen for an image; informative only.
CREATE TABLE image_refs (
    image_id     bigint NOT NULL REFERENCES images ON DELETE CASCADE,
    reference    text NOT NULL,
    last_seen_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (image_id, reference)
);

-- Package names, normalized per ecosystem (lowercase); name_display keeps the original.
CREATE TABLE software_packages (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    ecosystem    text NOT NULL,
    name         text NOT NULL,
    name_display text NOT NULL,
    UNIQUE (ecosystem, name)
);
CREATE INDEX software_packages_name_trgm ON software_packages USING gin (name gin_trgm_ops);

-- One inventory per host or per image.
CREATE TABLE inventories (
    id               bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    host_resource_id bigint REFERENCES resources ON DELETE CASCADE,
    image_id         bigint REFERENCES images ON DELETE CASCADE,
    source           text NOT NULL CHECK (source IN ('agent', 'registry', 'lambda_runtime')),
    collected_at     timestamptz NOT NULL,
    CHECK (num_nonnulls(host_resource_id, image_id) = 1)
);
CREATE UNIQUE INDEX inventories_host ON inventories (host_resource_id) WHERE host_resource_id IS NOT NULL;
CREATE UNIQUE INDEX inventories_image ON inventories (image_id) WHERE image_id IS NOT NULL;

CREATE TABLE inventory_items (
    inventory_id bigint NOT NULL REFERENCES inventories ON DELETE CASCADE,
    package_id   bigint NOT NULL REFERENCES software_packages,
    kind         text NOT NULL CHECK (kind IN ('os_package', 'runtime', 'library')),
    version_raw  text NOT NULL,
    version_norm int[],
    location     text
);
CREATE INDEX inventory_items_package ON inventory_items (package_id) INCLUDE (inventory_id);
CREATE INDEX inventory_items_inventory ON inventory_items (inventory_id);

-- Containers running on a host. The image may not be known yet.
CREATE TABLE docker_containers (
    id               bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    host_resource_id bigint NOT NULL REFERENCES resources ON DELETE CASCADE,
    container_id     text NOT NULL,
    name             text NOT NULL,
    image_id         bigint REFERENCES images ON DELETE SET NULL,
    state            text NOT NULL,
    last_seen_at     timestamptz NOT NULL,
    UNIQUE (host_resource_id, container_id)
);
CREATE INDEX docker_containers_image ON docker_containers (image_id);

-- Workloads of a cluster and the images of their containers.
CREATE TABLE k8s_workloads (
    id                  bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    cluster_resource_id bigint NOT NULL REFERENCES resources ON DELETE CASCADE,
    namespace           text NOT NULL,
    kind                text NOT NULL,
    name                text NOT NULL,
    last_seen_at        timestamptz NOT NULL,
    UNIQUE (cluster_resource_id, namespace, kind, name)
);

CREATE TABLE workload_images (
    workload_id    bigint NOT NULL REFERENCES k8s_workloads ON DELETE CASCADE,
    container_name text NOT NULL,
    image_id       bigint NOT NULL REFERENCES images ON DELETE CASCADE,
    PRIMARY KEY (workload_id, container_name)
);
CREATE INDEX workload_images_image ON workload_images (image_id);

-- Serverless resources that run an image: Lambda with an image, Cloud Run.
CREATE TABLE resource_images (
    resource_id    bigint NOT NULL REFERENCES resources ON DELETE CASCADE,
    container_name text NOT NULL DEFAULT '',
    image_id       bigint NOT NULL REFERENCES images ON DELETE CASCADE,
    PRIMARY KEY (resource_id, container_name)
);
CREATE INDEX resource_images_image ON resource_images (image_id);

-- Why a resource has or lacks an internal inventory.
CREATE TABLE resource_inventory_status (
    resource_id bigint PRIMARY KEY REFERENCES resources ON DELETE CASCADE,
    status      text NOT NULL CHECK (status IN ('ok', 'no_agent', 'agent_stale', 'registry_inaccessible', 'runtime_only',
                                                'not_supported', 'pending_scan', 'scan_failed')),
    reason      text,
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX resource_inventory_status_status ON resource_inventory_status (status);

-- Where an image runs: containers of hosts, workloads of clusters, serverless.
CREATE VIEW image_usages AS
SELECT d.image_id, d.host_resource_id AS resource_id, 'container'::text AS via, d.name AS detail
FROM docker_containers d WHERE d.image_id IS NOT NULL
UNION ALL
SELECT wi.image_id, w.cluster_resource_id, 'workload', w.namespace || '/' || w.kind || '/' || w.name || ' (' || wi.container_name || ')'
FROM workload_images wi JOIN k8s_workloads w ON w.id = wi.workload_id
UNION ALL
SELECT ri.image_id, ri.resource_id, 'serverless', ri.container_name
FROM resource_images ri;

-- +goose Down
DROP VIEW image_usages;
DROP TABLE resource_inventory_status, resource_images, workload_images, k8s_workloads, docker_containers,
    inventory_items, inventories, software_packages, image_refs, images;
