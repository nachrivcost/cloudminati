-- +goose Up
ALTER TABLE users ADD COLUMN oidc_issuer text;
CREATE UNIQUE INDEX users_oidc_key ON users (oidc_issuer, oidc_subject) WHERE oidc_subject IS NOT NULL;

-- State of an OIDC login between the redirect to the IdP and its callback.
CREATE TABLE oidc_logins (
    state_hash bytea PRIMARY KEY,
    nonce      text NOT NULL,
    verifier   text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE oidc_logins;
DROP INDEX users_oidc_key;
ALTER TABLE users DROP COLUMN oidc_issuer;
