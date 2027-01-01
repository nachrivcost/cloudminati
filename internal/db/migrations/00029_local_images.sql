-- +goose Up
-- Images built on a host have their own digest space: an agent never touches a registry image.
ALTER TABLE images DROP CONSTRAINT images_digest_key;
CREATE UNIQUE INDEX images_digest_key ON images (digest) WHERE registry <> 'local';
CREATE UNIQUE INDEX images_local_digest_key ON images (digest) WHERE registry = 'local';

-- +goose Down
DROP INDEX images_local_digest_key;
DROP INDEX images_digest_key;
ALTER TABLE images ADD CONSTRAINT images_digest_key UNIQUE (digest);
