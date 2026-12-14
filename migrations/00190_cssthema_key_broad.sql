-- +goose Up
-- De bewaarde API-key voor cssthema mag meer dan pagina's aanleveren (1/12):
-- bij het bewaren nagekeken, voor een melding in Aandacht nodig.
ALTER TABLE publish_cssthema ADD COLUMN key_broad boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE publish_cssthema DROP COLUMN key_broad;
