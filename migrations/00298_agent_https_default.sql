-- +goose Up
-- Security review CF-03: new installations give agents the server's own
-- HTTPS listener (with its key pinned) as the default address instead of
-- plain HTTP. Installations that already have users keep plain HTTP as
-- their default until an administrator sets an HTTPS address.
ALTER TABLE agent_endpoint_settings ADD COLUMN https_default boolean NOT NULL DEFAULT true;

INSERT INTO agent_endpoint_settings (https_default)
SELECT false WHERE EXISTS (SELECT 1 FROM users)
ON CONFLICT ((true)) DO UPDATE SET https_default = false;

-- +goose Down
ALTER TABLE agent_endpoint_settings DROP COLUMN https_default;
