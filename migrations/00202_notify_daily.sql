-- +goose Up
-- Backlog 19: een dagoverzicht om 8 uur; daily_sent_on houdt bij of het
-- vandaag al vertrok.
ALTER TABLE notify_settings ADD COLUMN daily_sent_on date;

-- +goose Down
ALTER TABLE notify_settings DROP COLUMN daily_sent_on;
