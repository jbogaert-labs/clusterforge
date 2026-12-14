-- +goose Up
-- Backlog 10: bij uitloggen ook de sessie bij Authentik beëindigen
-- (RP-initiated logout via end_session_endpoint).
ALTER TABLE oidc_settings ADD COLUMN logout_at_provider boolean NOT NULL DEFAULT true;

-- +goose Down
ALTER TABLE oidc_settings DROP COLUMN logout_at_provider;
