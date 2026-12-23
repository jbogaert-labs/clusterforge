-- +goose Up
-- Removing the Zabbix agent from a node: zabbix-agent2, its package
-- source, /etc/zabbix, the docker group membership of the zabbix user and
-- the collectors of the Zabbix templates per application. A row here
-- keeps automatic apply (agent and templates) away from the node until
-- someone applies the agent again by hand.
CREATE TABLE zabbix_agent_removals (
    node_id      uuid PRIMARY KEY REFERENCES nodes (id) ON DELETE CASCADE,
    job_id       uuid,
    requested_at timestamptz NOT NULL DEFAULT now(),
    removed_at   timestamptz,
    error        text NOT NULL DEFAULT ''
);

-- +goose Down
DROP TABLE zabbix_agent_removals;
