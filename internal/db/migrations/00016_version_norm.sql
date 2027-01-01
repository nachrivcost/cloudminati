-- +goose Up
-- Numeric components of managed service and runtime versions, for the version search.
ALTER TABLE resources ADD COLUMN version_norm int[];
CREATE INDEX resources_version ON resources (version_product, version_norm) WHERE deleted_at IS NULL AND version_product IS NOT NULL;

-- +goose Down
DROP INDEX resources_version;
ALTER TABLE resources DROP COLUMN version_norm;
