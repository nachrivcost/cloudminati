-- +goose Up
CREATE TABLE collection_cursors (
    account_id   bigint NOT NULL REFERENCES cloud_accounts ON DELETE CASCADE,
    -- e.g. cloudtrail:eu-west-1
    source       text NOT NULL,
    cursor_time  timestamptz NOT NULL,
    cursor_token text NOT NULL DEFAULT '',
    updated_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (account_id, source)
);

CREATE TABLE audit_events (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    account_id    bigint NOT NULL REFERENCES cloud_accounts ON DELETE CASCADE,
    provider      text NOT NULL,
    event_id      text NOT NULL,
    occurred_at   timestamptz NOT NULL,
    event_name    text NOT NULL,
    resource_refs text[] NOT NULL DEFAULT '{}',
    principal     jsonb NOT NULL,
    raw           jsonb,
    correlated    boolean NOT NULL DEFAULT false,
    fetched_at    timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX audit_events_key ON audit_events (provider, event_id);
CREATE INDEX audit_events_account ON audit_events (account_id, occurred_at);
CREATE INDEX audit_events_refs ON audit_events USING gin (resource_refs);
CREATE INDEX audit_events_occurred ON audit_events (occurred_at);

ALTER TABLE cloud_accounts
    ADD COLUMN audit_status     text CHECK (audit_status IN ('ok', 'partial', 'unavailable', 'not_supported', 'error')),
    ADD COLUMN audit_error      text,
    ADD COLUMN audit_checked_at timestamptz;

-- +goose Down
ALTER TABLE cloud_accounts DROP COLUMN audit_status, DROP COLUMN audit_error, DROP COLUMN audit_checked_at;
DROP TABLE audit_events;
DROP TABLE collection_cursors;
