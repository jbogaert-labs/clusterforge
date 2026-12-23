-- +goose Up
-- Backlog 288 (SSO-principe van de beheerder, 1/12): een Authentik-gebruiker wordt
-- alleen expliciet aan een bestaand account gekoppeld, vanuit het eigen
-- profiel (mode link). Koppelen op gebruikersnaam verdwijnt.
ALTER TABLE oidc_login_states DROP CONSTRAINT IF EXISTS oidc_login_states_mode_check;
ALTER TABLE oidc_login_states ADD CONSTRAINT oidc_login_states_mode_check CHECK (mode IN ('login', 'reauth', 'link'));
ALTER TABLE oidc_settings ALTER COLUMN link_by_username SET DEFAULT false;
UPDATE oidc_settings SET link_by_username = false;

-- +goose Down
DELETE FROM oidc_login_states WHERE mode = 'link';
ALTER TABLE oidc_login_states DROP CONSTRAINT IF EXISTS oidc_login_states_mode_check;
ALTER TABLE oidc_login_states ADD CONSTRAINT oidc_login_states_mode_check CHECK (mode IN ('login', 'reauth'));
