-- +goose Up
-- Sinds wanneer een pagina niet in cssthema geraakt (30/11): na een dag
-- volgt een melding in Aandacht nodig.
ALTER TABLE publish_cssthema_pages ADD COLUMN failing_since timestamptz;

-- +goose Down
ALTER TABLE publish_cssthema_pages DROP COLUMN failing_since;
