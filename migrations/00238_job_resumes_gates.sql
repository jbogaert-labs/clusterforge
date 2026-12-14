-- +goose Up
-- Bug 7/12 (homepage b6eec42): een taak die wachtte op de load-gate brak af
-- met "de taak werd te vaak onderbroken" toen de server een paar keer netjes
-- herstartte (updates van ClusterForge zelf). resumes telt die nette
-- hervattingen; ze tellen niet mee voor MaxAttempts.
-- gates_skipped_*: een beheerder koos "Toch doorgaan": de load-gate laat de
-- rest van deze taak door (auditlog: job.gates_skipped).
ALTER TABLE jobs
    ADD COLUMN resumes          integer NOT NULL DEFAULT 0,
    ADD COLUMN gates_skipped_by uuid REFERENCES users (id) ON DELETE SET NULL,
    ADD COLUMN gates_skipped_at timestamptz;

-- +goose Down
ALTER TABLE jobs DROP COLUMN gates_skipped_at, DROP COLUMN gates_skipped_by, DROP COLUMN resumes;
