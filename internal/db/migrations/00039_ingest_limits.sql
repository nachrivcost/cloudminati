-- +goose Up
-- The agent whose report queued the scan of an image, so one agent cannot fill the scan queue and
-- a revoked one leaves nothing waiting in it.
ALTER TABLE images ADD COLUMN requested_by bigint REFERENCES agents ON DELETE SET NULL;
ALTER TABLE images ADD COLUMN scan_queued_at timestamptz;
-- Images nobody runs or reports any more are removed by retention.
ALTER TABLE images ADD COLUMN last_seen_at timestamptz NOT NULL DEFAULT now();
CREATE INDEX images_requested_by ON images (requested_by) WHERE requested_by IS NOT NULL;

-- Mailbox objects rejected before they had an agent: they are not downloaded again until they change.
CREATE TABLE mailbox_rejects (
    account_id  bigint NOT NULL REFERENCES cloud_accounts ON DELETE CASCADE,
    mailbox_key text NOT NULL,
    etag        text NOT NULL,
    PRIMARY KEY (account_id, mailbox_key)
);

-- One agent per machine, also when two reports arrive at once.
UPDATE agents a SET resource_id = NULL, link_mode = NULL, link_note = 'another agent is linked to the same machine'
WHERE EXISTS (SELECT 1 FROM agents b WHERE b.resource_id = a.resource_id AND b.id < a.id);
DROP INDEX agents_resource;
CREATE UNIQUE INDEX agents_resource ON agents (resource_id) WHERE resource_id IS NOT NULL;

-- +goose Down
DROP INDEX agents_resource;
CREATE INDEX agents_resource ON agents (resource_id) WHERE resource_id IS NOT NULL;
DROP TABLE mailbox_rejects;
DROP INDEX images_requested_by;
ALTER TABLE images DROP COLUMN last_seen_at, DROP COLUMN scan_queued_at, DROP COLUMN requested_by;
