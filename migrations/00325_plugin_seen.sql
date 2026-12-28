-- +goose Up
-- When this installation first saw each plugin. A plugin that comes with an
-- update is off until someone turns it on, so the list of plugins marks it as
-- new. initial: the plugin was there when the installation started to keep
-- track, so it is not new.
CREATE TABLE plugin_seen (
    key      text PRIMARY KEY,
    seen_at  timestamptz NOT NULL DEFAULT now(),
    -- The version of the server that brought the plugin.
    version  text NOT NULL DEFAULT '',
    initial  boolean NOT NULL DEFAULT false,
    -- When an administrator marked the new plugins as seen.
    acked_at timestamptz
);

-- An existing installation (one that already has a user) knows the plugins of
-- release 0.23.1: what the update brings on top of them is new. A new
-- installation starts with an empty table, and the server then notes every
-- plugin it has as known.
INSERT INTO plugin_seen (key, initial)
SELECT k, true
FROM (VALUES
    ('opnsense'),
    ('truenas'),
    ('pbs'),
    ('aiverslag'),
    ('zabbix'),
    ('zabbixtemplates'),
    ('crowdsec'),
    ('soc'),
    ('kwetsbaarheden'),
    ('verharding-baseline'),
    ('beveiligingsupdates'),
    ('publicatie'),
    ('cloudflare'),
    ('zone-optimalisatie'),
    ('lookforge'),
    ('kubernetes'),
    ('gitops'),
    ('docker'),
    ('losse-containers'),
    ('docker-subnetten'),
    ('ntfy'),
    ('centrale-meldingen'),
    ('seaweed-controle'),
    ('vip-bereik'),
    ('zfs'),
    ('firewallvereisten'),
    ('configbackup'),
    ('configbestanden'),
    ('veiligheidskopie'),
    ('over-updates'),
    ('databasebeheer'),
    ('assistant'),
    ('ai'),
    ('ai-diagnose'),
    ('ollama-toegang'),
    ('modlab'),
    ('lokale-ai'),
    ('clusterforge-monitoring'),
    ('firewall-logs'),
    ('network-discovery'),
    ('monitoring-logs'),
    ('kernproblemen'),
    ('meldknoppen'),
    ('oorzaakgevolg'),
    ('takenbewaking'),
    ('meldcontext'),
    ('sjabloonmonitoring'),
    ('publicatiecheck'),
    ('meldoefening')
) AS known (k)
WHERE EXISTS (SELECT 1 FROM users);

-- +goose Down
DROP TABLE plugin_seen;
