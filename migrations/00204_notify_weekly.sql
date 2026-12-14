-- +goose Up
-- Backlog 26: elke maandag om 8 uur een melding met de link naar het
-- weekrapport; weekly_sent_on houdt bij of die van deze week al vertrok.
ALTER TABLE notify_settings ADD COLUMN weekly_sent_on date;

-- +goose Down
ALTER TABLE notify_settings DROP COLUMN weekly_sent_on;
