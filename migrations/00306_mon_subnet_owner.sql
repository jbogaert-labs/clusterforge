-- +goose Up
-- A subnet rule may only switch hosts it created itself. host_created marks
-- the hosts a rule added (not the ones it merely linked); disabled_by_rule
-- marks a host the rule switched off, so it only switches that host back on.
ALTER TABLE mon_subnet_found
    ADD COLUMN host_created boolean NOT NULL DEFAULT false,
    ADD COLUMN disabled_by_rule boolean NOT NULL DEFAULT false;

-- Existing installations: a host the rule added carries the tag
-- discovered=<rule name>; a linked host does not.
UPDATE mon_subnet_found f SET host_created = true
FROM mon_hosts h, mon_subnet_rules r
WHERE f.host_id = h.id AND r.id = f.rule_id
  AND h.tags @> jsonb_build_array(jsonb_build_object('tag', 'discovered', 'value', r.name));

-- Hosts that match the rule's own switch-off condition count as switched
-- off by the rule, so they come back on when they answer again.
UPDATE mon_subnet_found f SET disabled_by_rule = true
FROM mon_hosts h
WHERE f.host_id = h.id AND f.host_created AND NOT f.up AND NOT h.enabled;

-- +goose Down
ALTER TABLE mon_subnet_found DROP COLUMN disabled_by_rule, DROP COLUMN host_created;
