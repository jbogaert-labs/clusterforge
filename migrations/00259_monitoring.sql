-- +goose Up
-- Plugin monitoring (plan 20/12, phase 1): ClusterForge's own Zabbix-style
-- monitoring next to Zabbix. Configuration lives here; values go to
-- VictoriaMetrics (numbers) and VictoriaLogs (text and logs), never into
-- PostgreSQL. The columns follow the Zabbix export format (key, delay,
-- history, value_type, expression, priority) so imported templates keep
-- their meaning.

-- A template groups items and triggers. Value maps and macros travel with
-- the template, as in a Zabbix export.
CREATE TABLE mon_templates (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name        text NOT NULL UNIQUE CHECK (name <> ''),
    description text NOT NULL DEFAULT '',
    -- builtin: shipped with ClusterForge; zabbix: imported; custom: made here.
    source      text NOT NULL DEFAULT 'custom' CHECK (source IN ('builtin', 'zabbix', 'custom')),
    version     text NOT NULL DEFAULT '',
    macros      jsonb NOT NULL DEFAULT '[]',
    valuemaps   jsonb NOT NULL DEFAULT '[]',
    tags        jsonb NOT NULL DEFAULT '[]',
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

-- A monitored host: a ClusterForge node, or a device without an agent
-- (switch, UPS, website). mode says who alerts for it during the switch
-- from Zabbix: zabbix (CF only collects), both (CF alerts too) or cf.
CREATE TABLE mon_hosts (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    node_id    uuid UNIQUE REFERENCES nodes (id) ON DELETE CASCADE,
    name       text NOT NULL UNIQUE CHECK (name <> ''),
    address    text NOT NULL DEFAULT '',
    kind       text NOT NULL CHECK (kind IN ('node', 'device')),
    mode       text NOT NULL DEFAULT 'zabbix' CHECK (mode IN ('zabbix', 'both', 'cf')),
    macros     jsonb NOT NULL DEFAULT '[]',
    tags       jsonb NOT NULL DEFAULT '[]',
    enabled    boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK ((kind = 'node') = (node_id IS NOT NULL))
);

-- Items belong to a template or directly to a host.
CREATE TABLE mon_items (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    template_id   uuid REFERENCES mon_templates (id) ON DELETE CASCADE,
    host_id       uuid REFERENCES mon_hosts (id) ON DELETE CASCADE,
    key           text NOT NULL CHECK (key <> ''),
    name          text NOT NULL DEFAULT '',
    type          text NOT NULL CHECK (type IN ('builtin', 'agent', 'dependent', 'script', 'log',
                      'simple', 'http', 'snmp', 'trap', 'calculated', 'cluster', 'syslog')),
    value_type    text NOT NULL DEFAULT 'float' CHECK (value_type IN ('float', 'unsigned', 'char', 'text', 'log')),
    delay         text NOT NULL DEFAULT '1m',
    history       text NOT NULL DEFAULT '90d',
    trends        text NOT NULL DEFAULT '730d',
    units         text NOT NULL DEFAULT '',
    master_key    text NOT NULL DEFAULT '',
    params        jsonb NOT NULL DEFAULT '{}',
    preprocessing jsonb NOT NULL DEFAULT '[]',
    valuemap      text NOT NULL DEFAULT '',
    tags          jsonb NOT NULL DEFAULT '[]',
    description   text NOT NULL DEFAULT '',
    enabled       boolean NOT NULL DEFAULT true,
    CHECK ((template_id IS NULL) <> (host_id IS NULL)),
    CHECK ((type = 'dependent') = (master_key <> ''))
);
CREATE UNIQUE INDEX mon_items_template_key ON mon_items (template_id, key) WHERE template_id IS NOT NULL;
CREATE UNIQUE INDEX mon_items_host_key ON mon_items (host_id, key) WHERE host_id IS NOT NULL;

-- Triggers use the Zabbix expression syntax. scope cluster evaluates the
-- expression once per cluster over its nodes instead of once per host.
-- severity: 0 not classified, 1 information, 2 warning, 3 average,
-- 4 high, 5 disaster (as in Zabbix).
CREATE TABLE mon_triggers (
    id                  uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    template_id         uuid REFERENCES mon_templates (id) ON DELETE CASCADE,
    host_id             uuid REFERENCES mon_hosts (id) ON DELETE CASCADE,
    name                text NOT NULL CHECK (name <> ''),
    expression          text NOT NULL CHECK (expression <> ''),
    recovery_expression text NOT NULL DEFAULT '',
    severity            smallint NOT NULL DEFAULT 2 CHECK (severity BETWEEN 0 AND 5),
    scope               text NOT NULL DEFAULT 'host' CHECK (scope IN ('host', 'cluster')),
    -- Names of triggers in the same template this one depends on.
    depends_on          jsonb NOT NULL DEFAULT '[]',
    manual_close        boolean NOT NULL DEFAULT false,
    tags                jsonb NOT NULL DEFAULT '[]',
    description         text NOT NULL DEFAULT '',
    enabled             boolean NOT NULL DEFAULT true,
    CHECK ((template_id IS NULL) <> (host_id IS NULL))
);
CREATE UNIQUE INDEX mon_triggers_template_name ON mon_triggers (template_id, name) WHERE template_id IS NOT NULL;
CREATE UNIQUE INDEX mon_triggers_host_name ON mon_triggers (host_id, name) WHERE host_id IS NOT NULL;

-- A template applies to a host, to every node of a cluster, or to every
-- node with a role (from the cluster templates of ClusterForge).
CREATE TABLE mon_template_links (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    template_id uuid NOT NULL REFERENCES mon_templates (id) ON DELETE CASCADE,
    host_id     uuid REFERENCES mon_hosts (id) ON DELETE CASCADE,
    cluster_id  uuid REFERENCES clusters (id) ON DELETE CASCADE,
    role        text,
    CHECK (num_nonnulls(host_id, cluster_id, role) = 1)
);
CREATE UNIQUE INDEX mon_template_links_unique ON mon_template_links
    (template_id, coalesce(host_id::text, ''), coalesce(cluster_id::text, ''), coalesce(role, ''));

-- Problems: one row per trigger and host (or cluster) while it fires; the
-- row stays as history once resolved.
CREATE TABLE mon_problems (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    trigger_id      uuid REFERENCES mon_triggers (id) ON DELETE SET NULL,
    host_id         uuid REFERENCES mon_hosts (id) ON DELETE CASCADE,
    cluster_id      uuid REFERENCES clusters (id) ON DELETE CASCADE,
    name            text NOT NULL,
    severity        smallint NOT NULL CHECK (severity BETWEEN 0 AND 5),
    opened_at       timestamptz NOT NULL DEFAULT now(),
    resolved_at     timestamptz,
    acknowledged_at timestamptz,
    acknowledged_by uuid REFERENCES users (id) ON DELETE SET NULL,
    -- Why no alert went out: a ClusterForge task, maintenance, a
    -- dependency or the host mode. Empty means it alerted.
    suppressed      text NOT NULL DEFAULT '',
    last_value      text NOT NULL DEFAULT '',
    comments        jsonb NOT NULL DEFAULT '[]'
);
CREATE UNIQUE INDEX mon_problems_open ON mon_problems
    (trigger_id, coalesce(host_id::text, ''), coalesce(cluster_id::text, '')) WHERE resolved_at IS NULL;
CREATE INDEX mon_problems_recent ON mon_problems (opened_at DESC);

-- The proxies (cf-monproxy containers) report here.
CREATE TABLE mon_proxies (
    name       text PRIMARY KEY,
    hostname   text NOT NULL DEFAULT '',
    version    text NOT NULL DEFAULT '',
    started_at timestamptz NOT NULL DEFAULT now(),
    last_seen  timestamptz NOT NULL DEFAULT now(),
    stats      jsonb NOT NULL DEFAULT '{}'
);

-- +goose Down
DROP TABLE mon_proxies;
DROP TABLE mon_problems;
DROP TABLE mon_template_links;
DROP TABLE mon_triggers;
DROP TABLE mon_items;
DROP TABLE mon_hosts;
DROP TABLE mon_templates;
