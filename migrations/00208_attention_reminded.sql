-- +goose Up
-- Backlog 50: wanneer ClusterForge herinnerde dat een rode regel nog
-- openstaat. Eén keer per regel; verdwijnt ze en komt ze terug, dan kan
-- er opnieuw een herinnering komen.
ALTER TABLE attention_seen ADD COLUMN reminded_at timestamptz;

-- +goose Down
ALTER TABLE attention_seen DROP COLUMN reminded_at;
