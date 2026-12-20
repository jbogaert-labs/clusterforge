-- +goose Up
-- Maintenance windows: planned periods in which problems of the hosts in
-- scope do not alert (they are kept, marked as in maintenance, and alert
-- afterwards if they are still there). With collect = false the values of
-- those hosts are not kept either.
CREATE TABLE mon_maintenances (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name         text NOT NULL UNIQUE CHECK (name <> ''),
    description  text NOT NULL DEFAULT '',
    active_since timestamptz NOT NULL DEFAULT now(),
    active_till  timestamptz,
    timezone     text NOT NULL DEFAULT '',
    collect      boolean NOT NULL DEFAULT true,
    host_ids     uuid[] NOT NULL DEFAULT '{}',
    cluster_ids  uuid[] NOT NULL DEFAULT '{}',
    -- [{"tag": "hostgroup", "value": "Switches"}]: hosts with all these tags.
    host_tags    jsonb NOT NULL DEFAULT '[]',
    -- [{"type": "weekly", "every": 1, "days": [7], "start_time": "02:00", "duration": "2h"}]
    periods      jsonb NOT NULL DEFAULT '[]',
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE mon_maintenances;
