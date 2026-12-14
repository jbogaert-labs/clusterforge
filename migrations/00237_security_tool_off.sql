-- +goose Up
-- Een beveiligingstool uitzetten per cluster of per node (AIDE na 7/12:
-- "desnoods uitzetten"). Uit: geen installatie, run of basislijn meer (ook
-- niet gepland), wachtende acties vallen weg en een lopende run stopt.
CREATE TABLE security_tool_off (
    id         bigserial PRIMARY KEY,
    tool       text NOT NULL,
    cluster_id uuid REFERENCES clusters (id) ON DELETE CASCADE,
    node_id    uuid REFERENCES nodes (id) ON DELETE CASCADE,
    created_by uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK ((cluster_id IS NULL) <> (node_id IS NULL))
);
CREATE UNIQUE INDEX security_tool_off_cluster ON security_tool_off (tool, cluster_id) WHERE cluster_id IS NOT NULL;
CREATE UNIQUE INDEX security_tool_off_node ON security_tool_off (tool, node_id) WHERE node_id IS NOT NULL;

-- +goose Down
DROP TABLE security_tool_off;
