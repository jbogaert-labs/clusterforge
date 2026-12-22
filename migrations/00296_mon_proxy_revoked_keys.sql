-- +goose Up
-- Keys of monitoring proxies that were revoked. A key stays here when an
-- administrator removes it from the list, so it never works again.
CREATE TABLE mon_proxy_revoked_keys (
    nkey       text PRIMARY KEY,
    name       text NOT NULL,
    revoked_at timestamptz NOT NULL DEFAULT now()
);

INSERT INTO mon_proxy_revoked_keys (nkey, name, revoked_at)
SELECT nkey, name, coalesce(revoked_at, now()) FROM mon_proxy_keys WHERE status = 'revoked';

-- The address of a waiting key without its port, as new ones have it.
UPDATE mon_proxy_keys SET remote = regexp_replace(remote, '^\[?([^\]]*)\]?:[0-9]+$', '\1')
WHERE status = 'pending' AND remote ~ '^(\[.*\]|[^:]*):[0-9]+$';

-- +goose Down
DROP TABLE mon_proxy_revoked_keys;
