-- +goose Up
-- Every monitoring proxy gets its own key (an NATS nkey, ed25519) instead of
-- the one token all proxies shared (security review CF-06). The server keeps
-- the public key; the proxy keeps the private key in its own state directory.
-- A key is active (it may connect, with rights on its own subjects only),
-- pending (an unknown proxy tried to connect and waits for an administrator)
-- or revoked.
CREATE TABLE mon_proxy_keys (
    name        text PRIMARY KEY,
    nkey        text NOT NULL UNIQUE,
    status      text NOT NULL CHECK (status IN ('active', 'pending', 'revoked')),
    -- How the key came in: 'shared-token' (an existing proxy that still had
    -- the shared token), 'connect' (an unknown key asked to connect).
    source      text NOT NULL DEFAULT '',
    remote      text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now(),
    approved_at timestamptz,
    approved_by text NOT NULL DEFAULT '',
    revoked_at  timestamptz,
    last_seen   timestamptz
);

-- +goose Down
DROP TABLE mon_proxy_keys;
