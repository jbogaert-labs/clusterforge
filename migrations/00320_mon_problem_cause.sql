-- +goose Up
-- Cause above consequence (plugin oorzaakgevolg): a problem that follows
-- from an outage elsewhere points at the problem of that outage, so the
-- list can show it below its cause.
ALTER TABLE mon_problems ADD COLUMN cause_id uuid REFERENCES mon_problems (id) ON DELETE SET NULL;
CREATE INDEX mon_problems_cause ON mon_problems (cause_id) WHERE cause_id IS NOT NULL;

-- +goose Down
DROP INDEX mon_problems_cause;
ALTER TABLE mon_problems DROP COLUMN cause_id;
