-- +goose Up
-- Synced from the provider descriptors at startup.
CREATE TABLE normalized_types (
    id                     text PRIMARY KEY CHECK (id ~ '^[a-z][a-z0-9_]*$'),
    label_es               text NOT NULL,
    registered_by_provider text
);
