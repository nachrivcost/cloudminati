-- +goose Up
-- The scope that owns a resource can be wider than its region: GCP aggregated lists are one global scope.
ALTER TABLE resources ADD COLUMN scope_region text;
UPDATE resources SET scope_region = region;
ALTER TABLE resources ALTER COLUMN scope_region SET NOT NULL;
DROP INDEX resources_scope;
CREATE INDEX resources_scope ON resources (account_id, scope_region, collector) WHERE deleted_at IS NULL;

-- +goose Down
DROP INDEX resources_scope;
CREATE INDEX resources_scope ON resources (account_id, region, collector) WHERE deleted_at IS NULL;
ALTER TABLE resources DROP COLUMN scope_region;
