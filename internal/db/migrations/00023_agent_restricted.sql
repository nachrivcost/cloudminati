-- +goose Up
-- The agent ran without CAP_DAC_READ_SEARCH: its inventory misses private paths.
ALTER TABLE agents ADD COLUMN restricted boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE agents DROP COLUMN restricted;
