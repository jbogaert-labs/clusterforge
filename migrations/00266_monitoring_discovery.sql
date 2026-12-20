-- +goose Up
-- Low-level discovery (monitoring plan step 17): a discovery rule reads a
-- list of things on a host (file systems, interfaces, services, ...) and
-- makes items and triggers for each from its prototypes, as Zabbix does.

CREATE TABLE mon_discovery_rules (
    id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    template_id        uuid REFERENCES mon_templates (id) ON DELETE CASCADE,
    host_id            uuid REFERENCES mon_hosts (id) ON DELETE CASCADE,
    key                text NOT NULL CHECK (key <> ''),
    name               text NOT NULL DEFAULT '',
    type               text NOT NULL CHECK (type IN ('builtin', 'agent', 'dependent', 'script', 'simple', 'http', 'snmp', 'calculated')),
    delay              text NOT NULL DEFAULT '1h',
    -- How long a thing that is no longer discovered keeps its items.
    lifetime           text NOT NULL DEFAULT '7d',
    master_key         text NOT NULL DEFAULT '',
    params             jsonb NOT NULL DEFAULT '{}',
    preprocessing      jsonb NOT NULL DEFAULT '[]',
    -- [{"lld_macro": "{#NAME}", "path": "$.name"}]
    macro_paths        jsonb NOT NULL DEFAULT '[]',
    -- {"evaltype": "AND_OR", "conditions": [{"macro", "value", "operator"}]}
    filter             jsonb NOT NULL DEFAULT '{}',
    item_prototypes    jsonb NOT NULL DEFAULT '[]',
    trigger_prototypes jsonb NOT NULL DEFAULT '[]',
    description        text NOT NULL DEFAULT '',
    enabled            boolean NOT NULL DEFAULT true,
    CHECK ((template_id IS NULL) <> (host_id IS NULL)),
    CHECK ((type = 'dependent') = (master_key <> ''))
);
CREATE UNIQUE INDEX mon_discovery_rules_template_key ON mon_discovery_rules (template_id, key) WHERE template_id IS NOT NULL;
CREATE UNIQUE INDEX mon_discovery_rules_host_key ON mon_discovery_rules (host_id, key) WHERE host_id IS NOT NULL;

-- The last run of a rule on a host.
CREATE TABLE mon_discovery_state (
    rule_id    uuid NOT NULL REFERENCES mon_discovery_rules (id) ON DELETE CASCADE,
    host_id    uuid NOT NULL REFERENCES mon_hosts (id) ON DELETE CASCADE,
    ran_at     timestamptz NOT NULL DEFAULT now(),
    error      text NOT NULL DEFAULT '',
    entities   integer NOT NULL DEFAULT 0,
    PRIMARY KEY (rule_id, host_id)
);

-- Discovered items and triggers live on the host and remember their rule;
-- lost_at is set when the rule no longer finds their thing.
ALTER TABLE mon_items
    ADD COLUMN discovered_by uuid REFERENCES mon_discovery_rules (id) ON DELETE CASCADE,
    ADD COLUMN lost_at timestamptz;
ALTER TABLE mon_triggers
    ADD COLUMN discovered_by uuid REFERENCES mon_discovery_rules (id) ON DELETE CASCADE,
    ADD COLUMN lost_at timestamptz;
CREATE INDEX mon_items_discovered ON mon_items (discovered_by) WHERE discovered_by IS NOT NULL;
CREATE INDEX mon_triggers_discovered ON mon_triggers (discovered_by) WHERE discovered_by IS NOT NULL;

-- +goose Down
ALTER TABLE mon_triggers DROP COLUMN lost_at, DROP COLUMN discovered_by;
ALTER TABLE mon_items DROP COLUMN lost_at, DROP COLUMN discovered_by;
DROP TABLE mon_discovery_state;
DROP TABLE mon_discovery_rules;
