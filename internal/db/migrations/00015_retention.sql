-- +goose Up
-- Retention deletes the events older than a date in batches; change_events_occurred leaves out creations.
CREATE INDEX change_events_retention ON change_events (occurred_at);

-- +goose Down
DROP INDEX change_events_retention;
