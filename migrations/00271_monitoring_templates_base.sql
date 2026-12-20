-- +goose Up
-- Templates built on the official Zabbix templates.
--
-- Overrides of a discovery rule, as in Zabbix: per discovered thing that
-- matches a filter, skip, disable or change item and trigger prototypes
-- (for example no inode items on btrfs and zfs).
ALTER TABLE mon_discovery_rules ADD COLUMN overrides jsonb NOT NULL DEFAULT '[]';

-- Linked templates, by name: a host linked to a template also gets the
-- templates it links, as in Zabbix. Names, so a template can link one that
-- is imported later.
ALTER TABLE mon_templates ADD COLUMN linked text[] NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE mon_templates DROP COLUMN linked;
ALTER TABLE mon_discovery_rules DROP COLUMN overrides;
