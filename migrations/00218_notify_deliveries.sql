-- +goose Up
-- Backlog 233: elke aflevering naar een meldingskanaal, gelukt of niet, zodat
-- /api/v1/data/notify_channels over weken toont welk kanaal stilvalt. Geen
-- foutmelding: die kan het adres van een webhook bevatten. 30 dagen bewaard,
-- zoals notify_log.
CREATE TABLE notify_deliveries (
    id         bigserial PRIMARY KEY,
    ts         timestamptz NOT NULL DEFAULT now(),
    channel_id text NOT NULL,
    channel    text NOT NULL,
    kind       text NOT NULL,
    event      text NOT NULL DEFAULT '',
    ok         boolean NOT NULL,
    test       boolean NOT NULL DEFAULT false
);
CREATE INDEX notify_deliveries_ts ON notify_deliveries (ts);

-- +goose Down
DROP TABLE notify_deliveries;
