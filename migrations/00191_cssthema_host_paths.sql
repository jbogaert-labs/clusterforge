-- +goose Up
-- Extra pagina's voor één host (1/12), naast de extra pagina's voor alle hosts.
-- Sleutel is het domein, waarde de lijst paden.
ALTER TABLE publish_cssthema ADD COLUMN host_paths jsonb NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE publish_cssthema DROP COLUMN host_paths;
