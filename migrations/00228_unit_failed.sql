-- +goose Up
-- Opdracht Jonas 6/12: een dienst die langer dan een uur gefaald is, geeft
-- een melding (ntfy). Per node en unit: sinds wanneer ClusterForge hem
-- gefaald ziet, en wanneer de melding ging.
CREATE TABLE unit_failed (
    node_id uuid NOT NULL REFERENCES nodes (id) ON DELETE CASCADE,
    unit text NOT NULL,
    since timestamptz NOT NULL,
    notified_at timestamptz,
    PRIMARY KEY (node_id, unit)
);

-- +goose Down
DROP TABLE IF EXISTS unit_failed;
