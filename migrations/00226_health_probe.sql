-- +goose Up
-- HA 6/12, punt 3: de healthcheck van keepalived schrijft hier een rij
-- (GET /api/v1/health?write=true), zodat een vastgelopen database of schijf
-- het VIP doet verhuizen en niet alleen een gestopte server.
CREATE TABLE health_probe (
    id smallint PRIMARY KEY CHECK (id = 1),
    host text NOT NULL,
    at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE health_probe;
