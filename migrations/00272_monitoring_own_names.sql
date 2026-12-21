-- +goose Up
-- Imported templates use ClusterForge names: "Zabbix agent" becomes
-- "agent", and its server and proxy become the monitoring server and proxy.
-- New imports do this on reading; this renames what was imported before.
-- Item keys are lower case and do not change.

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION pg_temp.cf_own_names(t text) RETURNS text LANGUAGE sql IMMUTABLE AS $$
    SELECT replace(replace(replace(t, 'Zabbix agent', 'agent'), 'Zabbix server', 'monitoring server'), 'Zabbix proxy', 'monitoring proxy')
$$;
-- +goose StatementEnd

-- A template whose new name is already taken keeps its old name.
UPDATE mon_templates t SET name = pg_temp.cf_own_names(t.name)
WHERE t.name <> pg_temp.cf_own_names(t.name)
  AND NOT EXISTS (SELECT 1 FROM mon_templates o WHERE o.name = pg_temp.cf_own_names(t.name));

UPDATE mon_templates SET linked = ARRAY(
    SELECT pg_temp.cf_own_names(l) FROM unnest(linked) WITH ORDINALITY AS u(l, n) ORDER BY n)
WHERE array_to_string(linked, '|') LIKE '%Zabbix%';

UPDATE mon_templates SET description = pg_temp.cf_own_names(description),
    tags = pg_temp.cf_own_names(tags::text)::jsonb
WHERE source = 'zabbix';

UPDATE mon_items i SET name = pg_temp.cf_own_names(i.name), description = pg_temp.cf_own_names(i.description),
    tags = pg_temp.cf_own_names(i.tags::text)::jsonb
FROM mon_templates t WHERE t.id = i.template_id AND t.source = 'zabbix';

-- Trigger names are unique per template; renaming all of a template's
-- triggers at once keeps them unique, because the change is the same for all.
UPDATE mon_triggers r SET name = pg_temp.cf_own_names(r.name),
    expression = pg_temp.cf_own_names(r.expression),
    recovery_expression = pg_temp.cf_own_names(r.recovery_expression),
    depends_on = pg_temp.cf_own_names(r.depends_on::text)::jsonb,
    description = pg_temp.cf_own_names(r.description),
    tags = pg_temp.cf_own_names(r.tags::text)::jsonb
FROM mon_templates t WHERE t.id = r.template_id AND t.source = 'zabbix';

UPDATE mon_discovery_rules d SET name = pg_temp.cf_own_names(d.name),
    description = pg_temp.cf_own_names(d.description),
    item_prototypes = pg_temp.cf_own_names(d.item_prototypes::text)::jsonb,
    trigger_prototypes = pg_temp.cf_own_names(d.trigger_prototypes::text)::jsonb,
    overrides = pg_temp.cf_own_names(d.overrides::text)::jsonb
FROM mon_templates t WHERE t.id = d.template_id AND t.source = 'zabbix';

-- Triggers of other templates (the shipped ones) that depend on renamed
-- triggers of a linked template.
UPDATE mon_triggers SET depends_on = pg_temp.cf_own_names(depends_on::text)::jsonb
WHERE depends_on::text LIKE '%Zabbix%';

-- The helper lives only in this session; drop it so a later run in the same
-- connection (such as down and up again) can create it anew.
DROP FUNCTION pg_temp.cf_own_names(text);

-- +goose Down
SELECT 1;
