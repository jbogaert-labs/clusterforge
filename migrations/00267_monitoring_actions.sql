-- +goose Up
-- Alert actions of the monitoring plugin: which problems go to which
-- notification channels, with escalation steps, reminders and messages
-- when a problem is acknowledged or resolved (Zabbix "actions").

CREATE TABLE mon_actions (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name         text NOT NULL UNIQUE CHECK (name <> ''),
    enabled      boolean NOT NULL DEFAULT true,
    -- Lower runs first; only the order of the list in the UI.
    position     integer NOT NULL DEFAULT 0,
    -- {min_severity, clusters[], hosts[], tags[{tag,value}], name_match}
    conditions   jsonb NOT NULL DEFAULT '{}',
    -- [{after_minutes, repeat_minutes, channels[]}]; no channels = all.
    steps        jsonb NOT NULL DEFAULT '[]',
    on_recovery  boolean NOT NULL DEFAULT true,
    on_ack       boolean NOT NULL DEFAULT false,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);

-- Where each open problem is in the steps of each action that matched it.
CREATE TABLE mon_action_runs (
    problem_id    uuid NOT NULL REFERENCES mon_problems (id) ON DELETE CASCADE,
    action_id     uuid NOT NULL REFERENCES mon_actions (id) ON DELETE CASCADE,
    -- The last step sent, -1 before the first.
    step          integer NOT NULL DEFAULT -1,
    last_sent     timestamptz,
    -- The channels that got a message, for the recovery and ack messages;
    -- sent_all: a step went to every channel.
    sent_channels text[] NOT NULL DEFAULT '{}',
    sent_all      boolean NOT NULL DEFAULT false,
    PRIMARY KEY (problem_id, action_id)
);

-- The behaviour so far, as an action: every problem from warning up to
-- every channel, and a message when it is over.
INSERT INTO mon_actions (name, conditions, steps)
VALUES ('Alle problemen', '{"min_severity": 2}', '[{"after_minutes": 0, "repeat_minutes": 0, "channels": []}]');

-- +goose Down
DROP TABLE mon_action_runs;
DROP TABLE mon_actions;
