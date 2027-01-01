-- +goose Up
-- pending: waiting for its audit event; done: attributed or unknown; none: not attributable, such
-- as the resources present in the first collection of a scope.
ALTER TABLE change_events ADD COLUMN attribution text NOT NULL DEFAULT 'none' CHECK (attribution IN ('pending', 'done', 'none'));
CREATE INDEX change_events_pending ON change_events (account_id) WHERE attribution = 'pending';

-- Empty when the provider does not say.
ALTER TABLE audit_events ADD COLUMN region text NOT NULL DEFAULT '';
CREATE INDEX audit_events_uncorrelated ON audit_events (account_id, occurred_at) WHERE NOT correlated;

-- +goose Down
DROP INDEX audit_events_uncorrelated;
ALTER TABLE audit_events DROP COLUMN region;
DROP INDEX change_events_pending;
ALTER TABLE change_events DROP COLUMN attribution;
