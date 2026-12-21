-- +goose Up
-- SSH host keys of the targets of ssh.run items, kept by the server instead
-- of in the memory of each monitoring proxy (security review CF-14). The
-- first key a proxy sees for host:port is trusted; every proxy then gets it
-- with the check, also after a restart or a failover to another proxy. A
-- different key is refused until an administrator trusts it.
CREATE TABLE mon_ssh_host_keys (
    target              text PRIMARY KEY,
    fingerprint         text NOT NULL,
    first_seen          timestamptz NOT NULL DEFAULT now(),
    last_seen           timestamptz NOT NULL DEFAULT now(),
    seen_by             text NOT NULL DEFAULT '',
    -- A key that differs from the trusted one, as last seen.
    changed_fingerprint text NOT NULL DEFAULT '',
    changed_at          timestamptz,
    trusted_by          text NOT NULL DEFAULT ''
);

-- +goose Down
DROP TABLE mon_ssh_host_keys;
