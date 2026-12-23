-- +goose Up
-- Fewer automatic changes on a new installation. A new installation starts
-- with only the essentials on (nodes, clusters, updates, back-ups and
-- vulnerabilities), the hardening baseline and the Docker subnets only
-- propose their changes, and nothing changes on a node without an
-- administrator choosing it.
--
-- An existing installation (one that already has a user) keeps exactly what
-- it had: explicit rows for the plugins that used to be on by default, an
-- automatic baseline for LXC and VM, and automatic Docker subnets. A choice
-- that was already stored is never overwritten.

INSERT INTO plugins (key, enabled)
SELECT k, true
FROM (VALUES
    ('opnsense'),
    ('truenas'),
    ('pbs'),
    ('aiverslag'),
    ('zabbix'),
    ('crowdsec'),
    ('soc'),
    ('beveiligingsupdates'),
    ('publicatie'),
    ('cloudflare'),
    ('kubernetes'),
    ('gitops'),
    ('docker'),
    ('losse-containers'),
    ('docker-subnetten'),
    ('ntfy'),
    ('seaweed-controle'),
    ('vip-bereik'),
    ('zfs'),
    ('firewallvereisten'),
    ('configbackup'),
    ('configbestanden'),
    ('databasebeheer'),
    ('assistant'),
    ('ollama-toegang')
) AS v (k)
WHERE EXISTS (SELECT 1 FROM users)
ON CONFLICT (key) DO NOTHING;

INSERT INTO hardening_baseline (scope, mode)
SELECT k, 'auto'
FROM (VALUES ('lxc'), ('vm')) AS v (k)
WHERE EXISTS (SELECT 1 FROM users)
ON CONFLICT (scope) DO NOTHING;

-- Docker subnets: 'auto' changes daemon.json and the networks by itself,
-- 'voorstel' only shows what it would change. No row = voorstel.
CREATE TABLE dockernet_settings (
    id         boolean PRIMARY KEY DEFAULT true CHECK (id),
    mode       text NOT NULL CHECK (mode IN ('auto', 'voorstel')),
    updated_by uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

INSERT INTO dockernet_settings (mode)
SELECT 'auto'
WHERE EXISTS (SELECT 1 FROM users);

-- +goose Down
DROP TABLE dockernet_settings;
