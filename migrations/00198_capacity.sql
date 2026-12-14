-- +goose Up
-- Capaciteitsplanning (backlog 4): per dag de bezetting van elk
-- bestandssysteem van de nodes en van elke Proxmox-opslag, voor de trend
-- "vol binnen X weken". De drempel (weken) staat in capacity_settings.
CREATE TABLE capacity_history (
    kind       text NOT NULL,
    key        text NOT NULL,
    day        date NOT NULL,
    label      text NOT NULL,
    location   text NOT NULL DEFAULT '',
    href       text NOT NULL DEFAULT '',
    used_bytes bigint NOT NULL,
    size_bytes bigint NOT NULL,
    PRIMARY KEY (kind, key, day)
);
CREATE INDEX capacity_history_day_idx ON capacity_history (day);

CREATE TABLE capacity_settings (
    id         boolean PRIMARY KEY DEFAULT true CHECK (id),
    full_weeks integer NOT NULL DEFAULT 4 CHECK (full_weeks BETWEEN 1 AND 52),
    updated_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO capacity_settings (id) VALUES (true);

-- +goose Down
DROP TABLE capacity_settings;
DROP TABLE capacity_history;
