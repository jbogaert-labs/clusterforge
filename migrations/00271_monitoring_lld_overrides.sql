-- +goose Up
-- Overrides of a discovery rule, as in Zabbix: per discovered thing that
-- matches a filter, skip, disable or change item and trigger prototypes
-- (for example no inode items on btrfs and zfs).
ALTER TABLE mon_discovery_rules ADD COLUMN overrides jsonb NOT NULL DEFAULT '[]';

-- +goose Down
ALTER TABLE mon_discovery_rules DROP COLUMN overrides;
