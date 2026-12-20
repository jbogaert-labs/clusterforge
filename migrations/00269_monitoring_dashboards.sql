-- +goose Up
-- Dashboards of the monitoring plugin: a named grid of widgets (problems,
-- graphs, last values, host and cluster status, text). The widgets are a
-- JSON list; the web interface reads their data from the existing API.
CREATE TABLE mon_dashboards (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name        text NOT NULL UNIQUE CHECK (name <> ''),
    description text NOT NULL DEFAULT '',
    widgets     jsonb NOT NULL DEFAULT '[]',
    -- The dashboard the overview opens first.
    is_default  boolean NOT NULL DEFAULT false,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX mon_dashboards_default ON mon_dashboards (is_default) WHERE is_default;

-- +goose Down
DROP TABLE mon_dashboards;
