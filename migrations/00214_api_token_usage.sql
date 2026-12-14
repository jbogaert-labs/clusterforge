-- +goose Up
-- Backlog 98: aanvragen per API-token per dag, voor het weekrapport. Geen
-- verwijzende sleutel: een ingetrokken token blijft in het rapport van de
-- week waarin het nog gebruikt werd.
CREATE TABLE api_token_usage (
    token_id uuid NOT NULL,
    day      date NOT NULL,
    requests bigint NOT NULL DEFAULT 0,
    PRIMARY KEY (token_id, day)
);

-- +goose Down
DROP TABLE api_token_usage;
