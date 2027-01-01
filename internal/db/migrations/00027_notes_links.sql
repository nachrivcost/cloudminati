-- +goose Up
-- Notes and documentation links on any element.
CREATE TABLE notes (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    client_id      bigint REFERENCES clients ON DELETE CASCADE,
    project_id     bigint REFERENCES projects ON DELETE CASCADE,
    account_id     bigint REFERENCES cloud_accounts ON DELETE CASCADE,
    resource_id    bigint REFERENCES resources ON DELETE CASCADE,
    body_md        text NOT NULL CHECK (btrim(body_md) <> ''),
    author_user_id bigint REFERENCES users ON DELETE SET NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    CHECK (num_nonnulls(client_id, project_id, account_id, resource_id) = 1)
);
CREATE INDEX notes_client ON notes (client_id) WHERE client_id IS NOT NULL;
CREATE INDEX notes_project ON notes (project_id) WHERE project_id IS NOT NULL;
CREATE INDEX notes_account ON notes (account_id) WHERE account_id IS NOT NULL;
CREATE INDEX notes_resource ON notes (resource_id) WHERE resource_id IS NOT NULL;

CREATE TABLE doc_links (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    client_id   bigint REFERENCES clients ON DELETE CASCADE,
    project_id  bigint REFERENCES projects ON DELETE CASCADE,
    account_id  bigint REFERENCES cloud_accounts ON DELETE CASCADE,
    resource_id bigint REFERENCES resources ON DELETE CASCADE,
    title       text NOT NULL CHECK (btrim(title) <> ''),
    url         text NOT NULL CHECK (url ~* '^https?://'),
    created_by  bigint REFERENCES users ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    CHECK (num_nonnulls(client_id, project_id, account_id, resource_id) = 1)
);
CREATE INDEX doc_links_client ON doc_links (client_id) WHERE client_id IS NOT NULL;
CREATE INDEX doc_links_project ON doc_links (project_id) WHERE project_id IS NOT NULL;
CREATE INDEX doc_links_account ON doc_links (account_id) WHERE account_id IS NOT NULL;
CREATE INDEX doc_links_resource ON doc_links (resource_id) WHERE resource_id IS NOT NULL;

-- +goose Down
DROP TABLE doc_links;
DROP TABLE notes;
