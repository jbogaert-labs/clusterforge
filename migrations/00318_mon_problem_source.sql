-- +goose Up
-- A problem that no trigger of the monitoring raised: an alert of
-- ClusterForge itself (a service that is down, split-brain, a disk fault),
-- shown in the same list (plugin kernproblemen). source says where it
-- comes from and source_key is its fixed key there. The engine leaves such
-- a problem alone: its source opens it and ends it, and a person may close
-- it. no_end marks an alarm: its source says that something happened and
-- never that it is over, so its duration says nothing. source_quiet is why
-- the source sent no alert for it ('' when it did): suppressed says the
-- same, except during maintenance, and goes back to it afterwards.
ALTER TABLE mon_problems
    ADD COLUMN source       text NOT NULL DEFAULT '',
    ADD COLUMN source_key   text NOT NULL DEFAULT '',
    ADD COLUMN source_quiet text NOT NULL DEFAULT '',
    ADD COLUMN no_end       boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT mon_problems_source_key CHECK ((source = '') = (source_key = ''));
CREATE UNIQUE INDEX mon_problems_source_open ON mon_problems (source, source_key)
    WHERE resolved_at IS NULL AND source <> '';

-- +goose Down
DROP INDEX mon_problems_source_open;
ALTER TABLE mon_problems
    DROP CONSTRAINT mon_problems_source_key,
    DROP COLUMN no_end,
    DROP COLUMN source_quiet,
    DROP COLUMN source_key,
    DROP COLUMN source;
