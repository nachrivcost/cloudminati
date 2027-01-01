-- +goose Up
-- Agents that write their reports to a bucket of a cloud account. They have no
-- token: the account and the object key identify them.
ALTER TABLE agents ADD COLUMN account_id bigint REFERENCES cloud_accounts ON DELETE CASCADE;
ALTER TABLE agents ADD COLUMN mailbox_key text;
-- ETag of the last object read, so that an unchanged report is not downloaded again.
ALTER TABLE agents ADD COLUMN mailbox_etag text;
-- Why the last report was rejected; the agent cannot be told, so the UI shows it.
ALTER TABLE agents ADD COLUMN last_error text;
CREATE UNIQUE INDEX agents_mailbox ON agents (account_id, mailbox_key) WHERE mailbox_key IS NOT NULL;
-- Bucket of the account's agents when it is not the conventional cloudminati-agents-<account>.
ALTER TABLE cloud_accounts ADD COLUMN agent_bucket text;

-- +goose Down
ALTER TABLE cloud_accounts DROP COLUMN agent_bucket;
DROP INDEX agents_mailbox;
ALTER TABLE agents DROP COLUMN last_error, DROP COLUMN mailbox_etag, DROP COLUMN mailbox_key, DROP COLUMN account_id;
