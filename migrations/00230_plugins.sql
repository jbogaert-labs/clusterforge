-- +goose Up
-- Plugins (regel Jonas 6/12): elke functie die niet tot de kern hoort, is
-- een plugin die aan of uit staat. Zonder rij geldt de standaard uit de
-- catalogus (internal/plugins), zodat een bestaande installatie na de
-- update hetzelfde blijft werken.
CREATE TABLE plugins (
    key        text PRIMARY KEY,
    enabled    boolean NOT NULL,
    updated_by uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE plugins;
