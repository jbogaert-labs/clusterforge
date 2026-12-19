-- +goose Up
-- Crashreporter (Jonas 19/12, Instellingen → Crashreporter): fouten en
-- panics van de server, gegroepeerd per vingerafdruk (zelfde bron en
-- melding), zodat een beheerder ze kan exporteren en als bug melden op
-- GitHub. Alle servers van een ClusterForge-cluster schrijven hier; host
-- zegt welke. Geheimen worden vóór het bewaren weggepoetst.
CREATE TABLE crash_reports (
    id           bigserial PRIMARY KEY,
    fingerprint  text NOT NULL UNIQUE,
    level        text NOT NULL CHECK (level IN ('fatal', 'panic', 'error', 'warn')),
    source       text NOT NULL DEFAULT '',
    message      text NOT NULL,
    detail       text NOT NULL DEFAULT '',
    stack        text NOT NULL DEFAULT '',
    host         text NOT NULL DEFAULT '',
    version      text NOT NULL DEFAULT '',
    count        integer NOT NULL DEFAULT 1,
    first_seen   timestamptz NOT NULL DEFAULT now(),
    last_seen    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX crash_reports_last_seen ON crash_reports (last_seen DESC);

-- Eén rij: wat de crashreporter bijhoudt.
CREATE TABLE crash_report_settings (
    id                boolean PRIMARY KEY DEFAULT true CHECK (id),
    enabled           boolean NOT NULL DEFAULT true,
    min_level         text NOT NULL DEFAULT 'error' CHECK (min_level IN ('error', 'warn')),
    keep              integer NOT NULL DEFAULT 200 CHECK (keep BETWEEN 20 AND 2000),
    redact_addresses  boolean NOT NULL DEFAULT true,
    updated_by        uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at        timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE crash_report_settings;
DROP TABLE crash_reports;
