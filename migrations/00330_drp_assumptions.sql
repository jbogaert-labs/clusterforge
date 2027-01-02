-- +goose Up
-- Disaster recovery plan (plugin rampenplan): the duration an administrator
-- chose for a kind of work nobody can time beforehand, such as repairing a
-- host or getting new hardware. The key names the kind of work; the plan
-- proposes a number for each. Without a row the plan counts with that
-- proposal.
CREATE TABLE drp_assumptions (
    key        text PRIMARY KEY CHECK (key <> '' AND length(key) <= 40),
    minutes    integer NOT NULL CHECK (minutes BETWEEN 1 AND 525600),
    updated_by uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE drp_assumptions;
