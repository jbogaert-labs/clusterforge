-- +goose Up
-- Why an item does not apply to a host (a container without temperature
-- sensors, a file system without inodes). Such an item has no value and no
-- error; empty for every other item.
ALTER TABLE mon_item_values ADD COLUMN not_applicable text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE mon_item_values DROP COLUMN not_applicable;
