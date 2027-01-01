-- +goose Up
-- before_audit: recorded before audit events were read, so never attributed. 00013 marked these
-- as none, which is kept for the resources present in the account's first sync.
ALTER TABLE change_events DROP CONSTRAINT change_events_attribution_check;
ALTER TABLE change_events ADD CONSTRAINT change_events_attribution_check CHECK (attribution IN ('pending', 'done', 'none', 'before_audit'));
UPDATE change_events ce SET attribution = 'before_audit'
WHERE attribution = 'none'
  AND NOT (change_kind = 'create' AND detected_at <= coalesce(
      (SELECT min(s.finished_at) FROM sync_runs s WHERE s.account_id = ce.account_id AND s.status IN ('completed', 'partial')),
      ce.detected_at));

-- +goose Down
UPDATE change_events SET attribution = 'none' WHERE attribution = 'before_audit';
ALTER TABLE change_events DROP CONSTRAINT change_events_attribution_check;
ALTER TABLE change_events ADD CONSTRAINT change_events_attribution_check CHECK (attribution IN ('pending', 'done', 'none'));
