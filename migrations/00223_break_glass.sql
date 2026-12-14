-- +goose Up
-- Backlog 327 (Jonas 1/12): een break-glass-account is een lokale noodweg
-- voor als Authentik plat ligt. Altijd beheerder, nooit aan Authentik
-- gekoppeld, en elke login ermee geeft een kritieke melding.
ALTER TABLE users ADD COLUMN break_glass boolean NOT NULL DEFAULT false;
ALTER TABLE users ADD CONSTRAINT users_break_glass_admin CHECK (NOT break_glass OR role = 'admin');
ALTER TABLE users ADD CONSTRAINT users_break_glass_local CHECK (NOT break_glass OR oidc_subject IS NULL);

-- +goose Down
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_break_glass_local;
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_break_glass_admin;
ALTER TABLE users DROP COLUMN IF EXISTS break_glass;
