-- +goose Up
-- Archief van het logboek. Het logboek (events) blijft append-only; alleen
-- het archief mag oude maanden eruit halen, en alleen als die maand in
-- dezelfde transactie gecomprimeerd in events_archive is gezet. Een maand
-- jonger dan 12 maanden blijft altijd staan, ook met de vlag.

CREATE TABLE events_archive (
    month       date PRIMARY KEY CHECK (month = date_trunc('month', month)::date),
    first_id    bigint NOT NULL,
    last_id     bigint NOT NULL,
    rows        integer NOT NULL CHECK (rows > 0),
    bytes       integer NOT NULL,
    sha256      text NOT NULL,
    data        bytea NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE events_archive_settings (
    id          integer PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    keep_months integer NOT NULL DEFAULT 0 CHECK (keep_months = 0 OR keep_months BETWEEN 12 AND 120),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    updated_by  uuid REFERENCES users(id) ON DELETE SET NULL
);
INSERT INTO events_archive_settings (id) VALUES (1);

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION events_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE'
       AND coalesce(current_setting('cf.events_archive', true), '') = 'on'
       AND OLD.ts < now() - interval '12 months'
       AND EXISTS (SELECT 1 FROM events_archive a
                   WHERE a.month = date_trunc('month', OLD.ts AT TIME ZONE 'UTC')::date
                     AND OLD.id BETWEEN a.first_id AND a.last_id) THEN
        RETURN OLD;
    END IF;
    RAISE EXCEPTION 'events is append-only';
END;
$$;

CREATE FUNCTION events_archive_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'events_archive is append-only';
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER events_archive_no_change BEFORE UPDATE OR DELETE ON events_archive
    FOR EACH ROW EXECUTE FUNCTION events_archive_append_only();
CREATE TRIGGER events_archive_no_truncate BEFORE TRUNCATE ON events_archive
    FOR EACH STATEMENT EXECUTE FUNCTION events_archive_append_only();

-- +goose Down
DROP TRIGGER events_archive_no_truncate ON events_archive;
DROP TRIGGER events_archive_no_change ON events_archive;
DROP FUNCTION events_archive_append_only();
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION events_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'events is append-only';
END;
$$;
-- +goose StatementEnd
DROP TABLE events_archive_settings;
DROP TABLE events_archive;
