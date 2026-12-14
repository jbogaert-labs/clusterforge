-- +goose Up
-- Opdracht Jonas 1/12: een vastgelopen MariaDB herstelt ClusterForge zelf.
-- Per cluster: auto (standaard, ook zonder rij), notify (alleen melden) of
-- off.
CREATE TABLE db_selfheal (
    cluster_id uuid PRIMARY KEY REFERENCES clusters (id) ON DELETE CASCADE,
    mode text NOT NULL DEFAULT 'auto' CHECK (mode IN ('auto', 'notify', 'off')),
    updated_at timestamptz NOT NULL DEFAULT now(),
    updated_by uuid REFERENCES users (id) ON DELETE SET NULL
);

-- Een vastgelopen MariaDB waar ClusterForge niet meer ingrijpt, is een eigen
-- onderwerp van een incident; subject_id is de node.
ALTER TABLE incident_subjects DROP CONSTRAINT incident_subjects_subject_type_check;
ALTER TABLE incident_subjects ADD CONSTRAINT incident_subjects_subject_type_check
    CHECK (subject_type IN ('cluster', 'node', 'service', 'test_run', 'app', 'cron', 'cron_job', 'unit', 'db_stuck'));

-- +goose Down
DELETE FROM incident_subjects WHERE subject_type = 'db_stuck';
ALTER TABLE incident_subjects DROP CONSTRAINT incident_subjects_subject_type_check;
ALTER TABLE incident_subjects ADD CONSTRAINT incident_subjects_subject_type_check
    CHECK (subject_type IN ('cluster', 'node', 'service', 'test_run', 'app', 'cron', 'cron_job', 'unit'));
DROP TABLE IF EXISTS db_selfheal;
