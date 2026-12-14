-- +goose Up
-- Backlog 278: de snapshot vóór Toepassen (backlog 270) per cluster uit te
-- zetten, voor een opslag of bind mounts zonder snapshots.
ALTER TABLE clusters ADD COLUMN apply_snapshot boolean NOT NULL DEFAULT true;

-- +goose Down
ALTER TABLE clusters DROP COLUMN apply_snapshot;
