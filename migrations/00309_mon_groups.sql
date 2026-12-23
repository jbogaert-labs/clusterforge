-- +goose Up
-- The open group alerts of the monitoring (one alert for a trigger that
-- fires on many hosts) and where each is in the steps of the alert actions.
-- Both used to hang on one problem of the group: when that host recovered
-- first, or that problem was acknowledged, the group stopped escalating.
CREATE TABLE mon_groups (
    -- No reference: a group whose trigger is deleted still ends.
    trigger_id uuid PRIMARY KEY,
    -- Identifies the group in the events about it, from its alert to its end.
    key        text NOT NULL,
    name       text NOT NULL,
    severity   smallint NOT NULL,
    cluster_id uuid REFERENCES clusters (id) ON DELETE SET NULL,
    opened_at  timestamptz NOT NULL
);

-- As mon_action_runs, for a group.
CREATE TABLE mon_group_runs (
    trigger_id    uuid NOT NULL REFERENCES mon_groups (trigger_id) ON DELETE CASCADE,
    action_id     uuid NOT NULL REFERENCES mon_actions (id) ON DELETE CASCADE,
    step          integer NOT NULL DEFAULT -1,
    last_sent     timestamptz,
    sent_channels text[] NOT NULL DEFAULT '{}',
    sent_all      boolean NOT NULL DEFAULT false,
    started_at    timestamptz NOT NULL,
    PRIMARY KEY (trigger_id, action_id)
);

-- The groups that are open now, with the problem that carried them.
INSERT INTO mon_groups (trigger_id, key, name, severity, opened_at)
SELECT DISTINCT ON (p.trigger_id) p.trigger_id, p.trigger_id::text || ':' || p.id::text,
    regexp_replace(p.suppressed, '^samengevoegd: (.*) op [0-9]+ hosts$', '\1'), p.severity, p.opened_at
FROM mon_problems p
WHERE p.resolved_at IS NULL AND p.trigger_id IS NOT NULL AND p.suppressed LIKE 'samengevoegd%'
ORDER BY p.trigger_id, EXISTS (SELECT 1 FROM mon_action_runs r WHERE r.problem_id = p.id) DESC, p.opened_at;

INSERT INTO mon_group_runs (trigger_id, action_id, step, last_sent, sent_channels, sent_all, started_at)
SELECT g.trigger_id, r.action_id, r.step, r.last_sent, r.sent_channels, r.sent_all, coalesce(r.started_at, g.opened_at)
FROM mon_groups g JOIN mon_action_runs r ON g.key = g.trigger_id::text || ':' || r.problem_id::text;

DELETE FROM mon_action_runs r USING mon_problems p
WHERE p.id = r.problem_id AND p.resolved_at IS NULL AND p.suppressed LIKE 'samengevoegd%';

-- +goose Down
DROP TABLE mon_group_runs;
DROP TABLE mon_groups;
