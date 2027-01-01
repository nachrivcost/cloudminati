-- +goose NO TRANSACTION
-- +goose Up
-- Deleting a resource cascades to its closed FQDN periods too, which resource_fqdns_open does not cover.
CREATE INDEX CONCURRENTLY resource_fqdns_resource ON resource_fqdns (resource_id);

-- +goose Down
DROP INDEX CONCURRENTLY resource_fqdns_resource;
