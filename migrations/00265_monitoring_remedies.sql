-- +goose Up
-- Remediation from a trigger (monitoring plan step 14): a trigger can run
-- one of the saved commands on the node of its problem, after a click or
-- by itself, with a snapshot first and never on two members of a cluster
-- at once.

-- A remedy belongs to a trigger by name, in a template or on a host, so it
-- survives a new version of the template (which renews its triggers).
CREATE TABLE mon_remedies (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    template_id   uuid REFERENCES mon_templates (id) ON DELETE CASCADE,
    host_id       uuid REFERENCES mon_hosts (id) ON DELETE CASCADE,
    trigger_name  text NOT NULL CHECK (trigger_name <> ''),
    command_id    uuid NOT NULL REFERENCES commands (id) ON DELETE CASCADE,
    -- confirm: a button on the problem; auto: ClusterForge runs it itself.
    mode          text NOT NULL DEFAULT 'confirm' CHECK (mode IN ('confirm', 'auto')),
    snapshot      boolean NOT NULL DEFAULT true,
    -- After failures in a row the automatic runs stop until an admin
    -- resumes them.
    failures      integer NOT NULL DEFAULT 0,
    paused_at     timestamptz,
    paused_reason text NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    CHECK ((template_id IS NULL) <> (host_id IS NULL))
);
CREATE UNIQUE INDEX mon_remedies_trigger ON mon_remedies (coalesce(template_id, host_id), trigger_name);

-- Every run, also the ones a guardrail stopped.
CREATE TABLE mon_remedy_runs (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    remedy_id    uuid REFERENCES mon_remedies (id) ON DELETE SET NULL,
    problem_id   uuid REFERENCES mon_problems (id) ON DELETE SET NULL,
    host_id      uuid REFERENCES mon_hosts (id) ON DELETE CASCADE,
    node_id      uuid REFERENCES nodes (id) ON DELETE CASCADE,
    cluster_id   uuid REFERENCES clusters (id) ON DELETE SET NULL,
    job_id       uuid REFERENCES jobs (id) ON DELETE SET NULL,
    command      text NOT NULL DEFAULT '',
    auto         boolean NOT NULL DEFAULT false,
    status       text NOT NULL CHECK (status IN ('running', 'ok', 'failed', 'skipped')),
    reason       text NOT NULL DEFAULT '',
    snapshot     text NOT NULL DEFAULT '',
    requested_by uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    finished_at  timestamptz
);
CREATE INDEX mon_remedy_runs_recent ON mon_remedy_runs (created_at DESC);
CREATE INDEX mon_remedy_runs_problem ON mon_remedy_runs (problem_id);

-- +goose Down
DROP TABLE mon_remedy_runs;
DROP TABLE mon_remedies;
