-- +goose Up
-- Plugin monitoring, phase 1 PR 4: the trigger engine. The last value of
-- every item per host, for the web interface and to know an item exists.
-- The history itself goes to VictoriaMetrics and VictoriaLogs, not here.
CREATE TABLE mon_item_values (
    host_id    uuid NOT NULL REFERENCES mon_hosts (id) ON DELETE CASCADE,
    key        text NOT NULL,
    value      text NOT NULL DEFAULT '',
    -- When value was read; error is the last failure (empty when fine).
    clock      timestamptz NOT NULL DEFAULT now(),
    error      text NOT NULL DEFAULT '',
    checked_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (host_id, key)
);

-- +goose Down
DROP TABLE mon_item_values;
