-- +goose Up
-- Backlog 25: de login-blokkades (backlog 13) in de database, zodat een
-- herstart of de tweede server van een HA-paar ze kent. key is "u:<naam>"
-- of "i:<adres>"; fails zijn de mislukte pogingen binnen het venster.
CREATE TABLE login_guard (
    key          text PRIMARY KEY,
    fails        timestamptz[] NOT NULL DEFAULT '{}',
    blocked_until timestamptz NOT NULL DEFAULT 'epoch',
    updated_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX login_guard_until_idx ON login_guard (blocked_until);

-- +goose Down
DROP TABLE login_guard;
