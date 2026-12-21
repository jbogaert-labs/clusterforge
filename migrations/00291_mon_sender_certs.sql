-- +goose Up
-- A client certificate per host for the sender protocol (security review
-- CF-07). The binary sender protocol has no login; with TLS and a
-- certificate that ClusterForge issued for one host, values for that host
-- are accepted as coming from it. Only the serial is kept, never the key.
CREATE TABLE mon_sender_certs (
    serial     text PRIMARY KEY,
    host_id    uuid NOT NULL REFERENCES mon_hosts (id) ON DELETE CASCADE,
    issued_at  timestamptz NOT NULL DEFAULT now(),
    not_after  timestamptz NOT NULL,
    issued_by  text NOT NULL DEFAULT '',
    revoked_at timestamptz
);
CREATE INDEX mon_sender_certs_host ON mon_sender_certs (host_id);

-- A host that only accepts sent values over TLS with its own certificate.
ALTER TABLE mon_hosts ADD COLUMN sender_tls_only boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE mon_hosts DROP COLUMN sender_tls_only;
DROP TABLE mon_sender_certs;
