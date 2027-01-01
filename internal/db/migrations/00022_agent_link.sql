-- +goose Up
-- How an agent got its resource: auto from its identity hints or manual; a manual link is never changed automatically.
ALTER TABLE agents ADD COLUMN link_mode text CHECK (link_mode IN ('auto', 'manual'));
-- Why an agent is not linked: no match or several candidates.
ALTER TABLE agents ADD COLUMN link_note text;

-- +goose Down
ALTER TABLE agents DROP COLUMN link_note, DROP COLUMN link_mode;
