-- +goose Up
-- The weekly drill of the alert chain (plugin meldoefening): every drill that
-- ran, with how it ended. The drill itself is a problem in the list, from the
-- source 'drill'; this table keeps what the page shows afterwards.
CREATE TABLE mon_drills (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    started_at      timestamptz NOT NULL,
    -- planned: started by the weekly moment; false: started by hand.
    planned         boolean NOT NULL DEFAULT true,
    -- The severity of the drill problem and how long it waited for its
    -- acknowledgement, as they were set when it started.
    severity        smallint NOT NULL,
    wait_minutes    integer NOT NULL,
    -- The problem of the drill. Problems are removed after a while, so no
    -- foreign key.
    problem_id      uuid,
    ended_at        timestamptz,
    -- '' while the drill runs. acknowledged: someone acknowledged it;
    -- missed: nobody did in time; stopped: it ended for another reason.
    outcome         text NOT NULL DEFAULT '' CHECK (outcome IN ('', 'acknowledged', 'missed', 'stopped')),
    acknowledged_by text NOT NULL DEFAULT '',
    ack_seconds     integer,
    -- How far the alert actions got: the highest step that was sent (0: no
    -- action sent anything).
    steps           integer NOT NULL DEFAULT 0
);

-- One drill runs at a time.
CREATE UNIQUE INDEX mon_drills_open ON mon_drills ((true)) WHERE ended_at IS NULL;
CREATE INDEX mon_drills_started ON mon_drills (started_at DESC);

-- +goose Down
DROP TABLE mon_drills;
