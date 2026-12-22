-- +goose Up
-- Switchover from Zabbix: Zabbix and ClusterForge name the same problem
-- differently. A rule maps Zabbix problems (a name pattern with *) to the
-- ClusterForge problems that stand for them, or marks them as not needed
-- for the switchover (ignore).
CREATE TABLE mon_problem_map (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    zabbix     text NOT NULL UNIQUE CHECK (zabbix <> ''),
    cf         text NOT NULL DEFAULT '',
    ignore     boolean NOT NULL DEFAULT false,
    note       text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK (ignore OR cf <> '')
);

-- +goose Down
DROP TABLE mon_problem_map;
