-- +goose Up
-- Business services with an SLA above the hosts (internal/monitor/services.go).
CREATE TABLE mon_services (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name         text NOT NULL UNIQUE,
    description  text NOT NULL DEFAULT '',
    parent_id    uuid REFERENCES mon_services (id) ON DELETE SET NULL,
    -- Tags a problem must carry to count for this service.
    problem_tags jsonb NOT NULL DEFAULT '[]',
    min_severity smallint NOT NULL DEFAULT 0 CHECK (min_severity BETWEEN 0 AND 5),
    algorithm    text NOT NULL DEFAULT 'worst' CHECK (algorithm IN ('worst', 'all')),
    sla_target   numeric(7, 4) NOT NULL DEFAULT 99.9 CHECK (sla_target BETWEEN 0 AND 100),
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX mon_problems_period ON mon_problems (opened_at, resolved_at);

-- +goose Down
DROP INDEX mon_problems_period;
DROP TABLE mon_services;
