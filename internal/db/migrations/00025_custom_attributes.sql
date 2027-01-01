-- +goose Up
-- Custom attributes: one value per attribute and element, never inherited.
CREATE TABLE attribute_definitions (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name       text NOT NULL CHECK (name = btrim(name) AND name <> ''),
    type       text NOT NULL CHECK (type IN ('bool', 'text', 'number', 'date', 'enum', 'multi_enum')),
    levels     text[] NOT NULL CHECK (cardinality(levels) > 0 AND levels <@ ARRAY['client', 'project', 'account', 'resource']),
    options    text[] NOT NULL DEFAULT '{}',
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX attribute_definitions_name ON attribute_definitions (lower(name));

CREATE TABLE attribute_values (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    definition_id bigint NOT NULL REFERENCES attribute_definitions ON DELETE CASCADE,
    client_id     bigint REFERENCES clients ON DELETE CASCADE,
    project_id    bigint REFERENCES projects ON DELETE CASCADE,
    account_id    bigint REFERENCES cloud_accounts ON DELETE CASCADE,
    resource_id   bigint REFERENCES resources ON DELETE CASCADE,
    value_bool    boolean,
    value_text    text,
    value_number  numeric,
    value_date    date,
    value_options text[],
    updated_by    bigint REFERENCES users ON DELETE SET NULL,
    updated_at    timestamptz NOT NULL DEFAULT now(),
    CHECK (num_nonnulls(client_id, project_id, account_id, resource_id) = 1),
    CHECK (num_nonnulls(value_bool, value_text, value_number, value_date, value_options) = 1)
);
CREATE UNIQUE INDEX attribute_values_client ON attribute_values (client_id, definition_id) WHERE client_id IS NOT NULL;
CREATE UNIQUE INDEX attribute_values_project ON attribute_values (project_id, definition_id) WHERE project_id IS NOT NULL;
CREATE UNIQUE INDEX attribute_values_account ON attribute_values (account_id, definition_id) WHERE account_id IS NOT NULL;
CREATE UNIQUE INDEX attribute_values_resource ON attribute_values (resource_id, definition_id) WHERE resource_id IS NOT NULL;
CREATE INDEX attribute_values_definition ON attribute_values (definition_id);

-- +goose Down
DROP TABLE attribute_values;
DROP TABLE attribute_definitions;
