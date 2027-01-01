-- +goose Up
-- Cluster agents in pull secrets mode scan images the instance cannot read. Their
-- inventory belongs to the agent: it never replaces the shared image of a digest.
ALTER TABLE agents ADD COLUMN pull_secrets boolean NOT NULL DEFAULT false;
ALTER TABLE images ADD COLUMN agent_id bigint REFERENCES agents ON DELETE CASCADE;
DROP INDEX images_digest_key;
CREATE UNIQUE INDEX images_digest_key ON images (digest) WHERE registry <> 'local' AND agent_id IS NULL;
CREATE UNIQUE INDEX images_agent_digest_key ON images (agent_id, digest) WHERE agent_id IS NOT NULL;
ALTER TABLE inventories DROP CONSTRAINT inventories_source_check;
ALTER TABLE inventories ADD CONSTRAINT inventories_source_check CHECK (source IN ('agent', 'registry', 'runtime', 'cluster_agent'));

-- +goose Down
DELETE FROM images WHERE agent_id IS NOT NULL;
DELETE FROM inventories WHERE source = 'cluster_agent';
ALTER TABLE inventories DROP CONSTRAINT inventories_source_check;
ALTER TABLE inventories ADD CONSTRAINT inventories_source_check CHECK (source IN ('agent', 'registry', 'runtime'));
DROP INDEX images_agent_digest_key;
DROP INDEX images_digest_key;
CREATE UNIQUE INDEX images_digest_key ON images (digest) WHERE registry <> 'local';
ALTER TABLE images DROP COLUMN agent_id;
ALTER TABLE agents DROP COLUMN pull_secrets;
