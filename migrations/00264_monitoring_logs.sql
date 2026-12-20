-- +goose Up
-- Plugin monitoring-logs (monitoring plan step 12): which logs ClusterForge
-- collects from the nodes into VictoriaLogs, and how far it got per node.

-- A rule: one source (the journal, a unit, a file under /var/log or a
-- container) on the nodes it covers (all, a cluster, a role or one node),
-- with the levels and an optional pattern. The agents read and mask the
-- lines; nothing new runs on the nodes.
CREATE TABLE mon_log_rules (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name       text NOT NULL UNIQUE,
    enabled    boolean NOT NULL DEFAULT true,
    cluster_id uuid REFERENCES clusters (id) ON DELETE CASCADE,
    role       text NOT NULL DEFAULT '',
    node_id    uuid REFERENCES nodes (id) ON DELETE CASCADE,
    kind       text NOT NULL CHECK (kind IN ('journal', 'file', 'docker')),
    source     text NOT NULL DEFAULT '',
    levels     text[] NOT NULL DEFAULT '{}',
    pattern    text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- Where the collection of a rule stands on a node.
CREATE TABLE mon_log_cursors (
    rule_id    uuid NOT NULL REFERENCES mon_log_rules (id) ON DELETE CASCADE,
    node_id    uuid NOT NULL REFERENCES nodes (id) ON DELETE CASCADE,
    last_ts    timestamptz,
    lines      bigint NOT NULL DEFAULT 0,
    error      text NOT NULL DEFAULT '',
    checked_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (rule_id, node_id)
);

-- The default rule: warnings and errors of the journal of every node.
INSERT INTO mon_log_rules (name, kind, levels)
VALUES ('Journaal: waarschuwingen en fouten', 'journal', '{warn,error}');

-- +goose Down
DROP TABLE mon_log_cursors;
DROP TABLE mon_log_rules;
