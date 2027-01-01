-- +goose NO TRANSACTION
-- +goose Up
-- Deleting a resource cascades to its closed IP periods too, which resource_ips_open does not cover.
CREATE INDEX CONCURRENTLY resource_ips_resource ON resource_ips (resource_id);

-- +goose Down
DROP INDEX CONCURRENTLY resource_ips_resource;
