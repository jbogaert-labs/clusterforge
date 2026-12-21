-- +goose Up
-- Host inventory of the monitoring plugin: fields entered by hand per host
-- (location, serial number, contact, ...). In mode automatic the fields
-- that the agent facts or an item with params.inventory_link fill are
-- computed when read and win over the hand-entered ones.
ALTER TABLE mon_hosts
    ADD COLUMN inventory      jsonb NOT NULL DEFAULT '{}',
    ADD COLUMN inventory_mode text  NOT NULL DEFAULT 'automatic'
        CHECK (inventory_mode IN ('disabled', 'manual', 'automatic'));

-- +goose Down
ALTER TABLE mon_hosts DROP COLUMN inventory, DROP COLUMN inventory_mode;
