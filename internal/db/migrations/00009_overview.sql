-- +goose Up
CREATE INDEX change_events_occurred ON change_events (occurred_at DESC) WHERE change_kind <> 'create';

-- +goose Down
DROP INDEX change_events_occurred;
