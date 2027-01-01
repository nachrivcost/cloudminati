-- +goose Up
-- Automatic linking of an HTTPS agent stays within its client when one is set.
ALTER TABLE agents ADD COLUMN client_id bigint REFERENCES clients ON DELETE RESTRICT;
CREATE INDEX agents_client ON agents (client_id) WHERE client_id IS NOT NULL;

-- +goose Down
ALTER TABLE agents DROP COLUMN client_id;
