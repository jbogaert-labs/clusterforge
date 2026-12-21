-- +goose Up
-- Monitoring scripts: a script that an administrator approves runs on the
-- agent of a node as the item cf.script[<name>,<args>]; its output is the
-- value. Changing the content takes the approval away.
CREATE TABLE mon_scripts (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name            text NOT NULL UNIQUE CHECK (name ~ '^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$'),
    description     text NOT NULL DEFAULT '',
    interpreter     text NOT NULL CHECK (interpreter IN ('sh', 'bash', 'python3', 'node')),
    content         text NOT NULL,
    sha256          text NOT NULL,
    timeout_seconds integer NOT NULL DEFAULT 10 CHECK (timeout_seconds BETWEEN 1 AND 60),
    privileged      boolean NOT NULL DEFAULT false,
    approved_sha256 text NOT NULL DEFAULT '',
    approved_by     text NOT NULL DEFAULT '',
    approved_at     timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE mon_scripts;
