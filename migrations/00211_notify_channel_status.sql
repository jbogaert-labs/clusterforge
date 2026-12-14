-- +goose Up
-- Backlog 92: de laatste aflevering per kanaal (test of echt), zodat de
-- webinterface naast elk kanaal toont of het werkt. Sleutel = kanaal-id.
ALTER TABLE notify_settings ADD COLUMN channel_status jsonb NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE notify_settings DROP COLUMN channel_status;
