-- +goose Up
-- Agents and their last report.

CREATE TABLE agents (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    kind           text NOT NULL CHECK (kind IN ('host', 'cluster')),
    name           text NOT NULL UNIQUE,
    transport      text NOT NULL DEFAULT 'https' CHECK (transport IN ('https', 'bucket')),
    -- SHA-256 of the token; bucket agents have none.
    token_hash     bytea UNIQUE,
    token_prefix   text,
    privileged     boolean NOT NULL DEFAULT false,
    resource_id    bigint REFERENCES resources ON DELETE SET NULL,
    agent_version  text,
    last_report_id uuid,
    last_report_at timestamptz,
    -- collected_at of the stored snapshot: older reports are ignored.
    collected_at   timestamptz,
    revoked_at     timestamptz,
    created_by     bigint REFERENCES users ON DELETE SET NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    CHECK (transport = 'bucket' OR token_hash IS NOT NULL)
);
CREATE INDEX agents_resource ON agents (resource_id) WHERE resource_id IS NOT NULL;

-- Last validated report of each agent: applied again when the agent is linked or moved.
CREATE TABLE agent_snapshots (
    agent_id    bigint PRIMARY KEY REFERENCES agents ON DELETE CASCADE,
    report      jsonb NOT NULL,
    received_at timestamptz NOT NULL
);

-- Host inventories written from an agent report, so that unlinking the agent removes them.
ALTER TABLE inventories ADD COLUMN agent_id bigint REFERENCES agents ON DELETE CASCADE;
CREATE UNIQUE INDEX inventories_agent ON inventories (agent_id) WHERE agent_id IS NOT NULL;

-- +goose Down
DROP INDEX inventories_agent;
ALTER TABLE inventories DROP COLUMN agent_id;
DROP TABLE agent_snapshots, agents;
