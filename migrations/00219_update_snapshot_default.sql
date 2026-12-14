-- +goose Up
-- Backlog 270 (Jonas 1/12): vóór elke update een back-up. Het beleid van
-- automatisch bijwerken neemt voortaan standaard een Proxmox-snapshot per
-- node, ook een beleid dat al bestond. Uitzetten kan nog per beleid.
ALTER TABLE update_policies ALTER COLUMN snapshot SET DEFAULT true;
UPDATE update_policies SET snapshot = true WHERE NOT snapshot;

-- +goose Down
ALTER TABLE update_policies ALTER COLUMN snapshot SET DEFAULT false;
