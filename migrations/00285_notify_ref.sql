-- +goose Up
-- The outcome and the deliveries of a notification carry what it was
-- about (a monitoring problem or a test alarm), so the monitoring can show
-- whether an alarm reached its channels.
ALTER TABLE notify_log ADD COLUMN ref text NOT NULL DEFAULT '';
ALTER TABLE notify_deliveries ADD COLUMN ref text NOT NULL DEFAULT '';
CREATE INDEX notify_log_ref ON notify_log (ref) WHERE ref <> '';
CREATE INDEX notify_deliveries_ref ON notify_deliveries (ref) WHERE ref <> '';

-- +goose Down
DROP INDEX notify_deliveries_ref;
DROP INDEX notify_log_ref;
ALTER TABLE notify_deliveries DROP COLUMN ref;
ALTER TABLE notify_log DROP COLUMN ref;
