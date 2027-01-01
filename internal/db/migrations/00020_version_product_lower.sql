-- +goose Up
-- The search compares lower(version_product); the plain column index could only be walked.
DROP INDEX resources_version;
CREATE INDEX resources_version ON resources (lower(version_product), version_norm) WHERE deleted_at IS NULL AND version_product IS NOT NULL;

-- +goose Down
DROP INDEX resources_version;
CREATE INDEX resources_version ON resources (version_product, version_norm) WHERE deleted_at IS NULL AND version_product IS NOT NULL;
