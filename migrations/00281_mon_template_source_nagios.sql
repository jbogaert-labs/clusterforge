-- +goose Up
-- Templates made by the import from a Nagios configuration get their own
-- source, so a later import only renews its own templates.
ALTER TABLE mon_templates DROP CONSTRAINT IF EXISTS mon_templates_source_check;
ALTER TABLE mon_templates ADD CONSTRAINT mon_templates_source_check CHECK (source IN ('builtin', 'zabbix', 'nagios', 'custom'));

-- +goose Down
UPDATE mon_templates SET source = 'custom' WHERE source = 'nagios';
ALTER TABLE mon_templates DROP CONSTRAINT IF EXISTS mon_templates_source_check;
ALTER TABLE mon_templates ADD CONSTRAINT mon_templates_source_check CHECK (source IN ('builtin', 'zabbix', 'custom'));
