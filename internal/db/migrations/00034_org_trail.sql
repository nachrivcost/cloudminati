-- +goose Up
-- Optional organization trail in S3 that replaces LookupEvents for the accounts of an AWS
-- organization: the logs prefix up to AWSLogs/<org id> and the bucket owner.
ALTER TABLE discovery_sources ADD COLUMN trail_uri text, ADD COLUMN trail_account_id text;
ALTER TABLE discovery_sources ADD CONSTRAINT discovery_sources_trail_check
    CHECK ((trail_uri IS NULL) = (trail_account_id IS NULL) AND (trail_uri IS NULL OR kind = 'aws_org'));

-- +goose Down
ALTER TABLE discovery_sources DROP CONSTRAINT discovery_sources_trail_check;
ALTER TABLE discovery_sources DROP COLUMN trail_uri, DROP COLUMN trail_account_id;
