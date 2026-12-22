-- +goose Up
-- Hosts imported from Nagios or Zabbix: macros that hold a credential become
-- secret macros, and the description of an imported check keeps only the name
-- of its command. New imports do this themselves.

UPDATE mon_items SET description = substring(description FROM '^Uit Nagios: [^!\s]*')
WHERE description ~ '^Uit Nagios: [^!\s]*[!\s]';

UPDATE mon_triggers SET description = substring(description FROM '^Uit Nagios: [^!\s]*')
WHERE description ~ '^Uit Nagios: [^!\s]*[!\s]';

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION pg_temp.cf_is_credential(m jsonb, ms jsonb) RETURNS boolean LANGUAGE sql IMMUTABLE AS $$
    SELECT coalesce(m->>'secret', '') <> 'true' AND coalesce(m->>'value', '') <> '' AND (
        (m->>'description' IN ('Uit Nagios (check_snmp -C)', 'Zabbix SNMP-interface')
            AND m->>'macro' IN ('{$SNMP_COMMUNITY}', '{$CF.SNMP.AUTHPASSPHRASE}', '{$CF.SNMP.PRIVPASSPHRASE}'))
        OR (starts_with(m->>'description', 'Nagios-variabele ') AND (
            m->>'macro' ~* '(pass|pwd|secret|token|community|cred|auth|login|key)'
            OR m->>'value' ~* '((pass|pwd|secret|token|community|cred|auth|login|key)[a-z0-9_-]*[=:]|://[^/\s@]+@|(^|\s)-[aAXC]\s*\S)'
            OR EXISTS (SELECT 1 FROM jsonb_array_elements(ms) o
                WHERE o->>'macro' = '{$SNMP_COMMUNITY}' AND o->>'value' = m->>'value'))))
$$;
-- +goose StatementEnd

UPDATE mon_hosts h SET macros = (
    SELECT jsonb_agg(CASE WHEN pg_temp.cf_is_credential(m, h.macros) THEN m || '{"secret": true}' ELSE m END ORDER BY n)
    FROM jsonb_array_elements(h.macros) WITH ORDINALITY AS u(m, n))
WHERE jsonb_typeof(h.macros) = 'array'
  AND EXISTS (SELECT 1 FROM jsonb_array_elements(h.macros) m WHERE pg_temp.cf_is_credential(m, h.macros));

DROP FUNCTION pg_temp.cf_is_credential(jsonb, jsonb);

-- +goose Down
SELECT 1;
