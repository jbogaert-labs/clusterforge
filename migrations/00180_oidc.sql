-- +goose Up
-- Inloggen via Authentik (OIDC) naast de lokale login (29/11). De lokale
-- login (wachtwoord + TOTP) blijft altijd als noodweg.

-- Eén rij met de instellingen; het clientgeheim staat versleuteld.
CREATE TABLE oidc_settings (
    id                 boolean PRIMARY KEY DEFAULT true CHECK (id),
    enabled            boolean NOT NULL DEFAULT false,
    issuer             text NOT NULL DEFAULT '',
    client_id          text NOT NULL DEFAULT '',
    client_secret      bytea,
    client_secret_key  text NOT NULL DEFAULT '',
    redirect_url       text NOT NULL DEFAULT '',
    button_label       text NOT NULL DEFAULT 'Inloggen met Authentik',
    admin_group        text NOT NULL DEFAULT '',
    viewer_group       text NOT NULL DEFAULT '',
    auto_create        boolean NOT NULL DEFAULT true,
    link_by_username   boolean NOT NULL DEFAULT true,
    -- trust_mfa: Authentik dwingt zelf MFA af in de flow; dan telt elke
    -- Authentik-login als tweestapsverificatie, ook zonder 'mfa' in amr.
    trust_mfa          boolean NOT NULL DEFAULT false,
    updated_at         timestamptz,
    updated_by         uuid REFERENCES users (id) ON DELETE SET NULL
);

ALTER TABLE users
    ADD COLUMN oidc_issuer  text,
    ADD COLUMN oidc_subject text;
CREATE UNIQUE INDEX users_oidc_key ON users (oidc_issuer, oidc_subject) WHERE oidc_subject IS NOT NULL;

-- Hoe een sessie ontstond: password (lokaal) of oidc. mfa: de sessie telt
-- als tweestapsverificatie (Authentik meldde MFA). reauth_at: laatste keer
-- dat de gebruiker opnieuw bevestigde via Authentik.
ALTER TABLE sessions
    ADD COLUMN auth_method text NOT NULL DEFAULT 'password',
    ADD COLUMN mfa         boolean NOT NULL DEFAULT false,
    ADD COLUMN reauth_at   timestamptz;

-- Lopende aanmeldingen bij Authentik (state → nonce en PKCE), in de
-- database zodat het ook werkt met ClusterForge zelf in HA.
CREATE TABLE oidc_login_states (
    state_hash    bytea PRIMARY KEY,
    browser_hash  bytea NOT NULL,
    nonce         text NOT NULL,
    verifier      text NOT NULL,
    mode          text NOT NULL CHECK (mode IN ('login', 'reauth')),
    return_to     text NOT NULL DEFAULT '/',
    redirect_url  text NOT NULL,
    session_id    bytea REFERENCES sessions (id) ON DELETE CASCADE,
    created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX oidc_login_states_created_idx ON oidc_login_states (created_at);

-- +goose Down
DROP TABLE oidc_login_states;
ALTER TABLE sessions DROP COLUMN reauth_at, DROP COLUMN mfa, DROP COLUMN auth_method;
DROP INDEX users_oidc_key;
ALTER TABLE users DROP COLUMN oidc_subject, DROP COLUMN oidc_issuer;
DROP TABLE oidc_settings;
