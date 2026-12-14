-- +goose Up
-- Backlog 31: sinds wanneer het doorsturen naar syslog faalt, voor Wat moet
-- ik doen (pas na 10 minuten, zodat een korte hapering niet telt).
ALTER TABLE syslog_forward ADD COLUMN failing_since timestamptz;

-- +goose Down
ALTER TABLE syslog_forward DROP COLUMN failing_since;
