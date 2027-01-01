-- +goose Up
-- Runtime-only inventories are also 1st gen Cloud Functions, not only Lambda .zip.
ALTER TABLE inventories DROP CONSTRAINT inventories_source_check;
UPDATE inventories SET source = 'runtime' WHERE source = 'lambda_runtime';
ALTER TABLE inventories ADD CONSTRAINT inventories_source_check CHECK (source IN ('agent', 'registry', 'runtime'));

-- +goose Down
ALTER TABLE inventories DROP CONSTRAINT inventories_source_check;
UPDATE inventories SET source = 'lambda_runtime' WHERE source = 'runtime';
ALTER TABLE inventories ADD CONSTRAINT inventories_source_check CHECK (source IN ('agent', 'registry', 'lambda_runtime'));
