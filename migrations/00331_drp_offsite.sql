-- +goose Up
-- Disaster recovery plan (plugin rampenplan): what goes along to the copy
-- off-site. Every app goes along until an administrator leaves it out, so
-- only an app that stays behind has a row: an app that is added later goes
-- along without anyone having to think of it.
CREATE TABLE drp_offsite_excluded (
    cluster_id uuid UNIQUE REFERENCES clusters (id) ON DELETE CASCADE,
    node_id    uuid UNIQUE REFERENCES nodes (id) ON DELETE CASCADE,
    updated_by uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK ((cluster_id IS NULL) <> (node_id IS NULL))
);

-- One row with what holds for the whole copy.
--   upload_kbit: how fast backups leave this site, in kbit/s. Zero while
--                nobody said it: the plan does not guess a speed.
--   others:      whether the backups of guests that are in no app go along.
CREATE TABLE drp_offsite_settings (
    id          boolean PRIMARY KEY DEFAULT true CHECK (id),
    upload_kbit integer NOT NULL DEFAULT 0 CHECK (upload_kbit BETWEEN 0 AND 100000000),
    others      boolean NOT NULL DEFAULT true,
    updated_by  uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at  timestamptz NOT NULL DEFAULT now()
);
INSERT INTO drp_offsite_settings (id) VALUES (true);

-- +goose Down
DROP TABLE drp_offsite_settings;
DROP TABLE drp_offsite_excluded;
