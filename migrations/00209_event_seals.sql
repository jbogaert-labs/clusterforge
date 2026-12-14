-- +goose Up
-- Backlog 75: een hashketen over het logboek. Elke regel van events krijgt
-- achteraf (na een halve minuut, als zijn transactie zeker klaar is) een
-- zegel: de sha256 van de regel (digest) en de sha256 van het vorige zegel
-- plus die digest (hash). Wie een regel wijzigt of verwijdert buiten de
-- triggers om, breekt de keten; Logboek → Echtheid laat het zien.
CREATE TABLE event_seals (
    seq       bigserial PRIMARY KEY,
    event_id  bigint NOT NULL UNIQUE,
    digest    bytea NOT NULL,
    hash      bytea NOT NULL,
    sealed_at timestamptz NOT NULL DEFAULT now()
);

-- +goose StatementBegin
CREATE FUNCTION event_seals_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'event_seals is append-only';
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER event_seals_no_change BEFORE UPDATE OR DELETE ON event_seals
    FOR EACH ROW EXECUTE FUNCTION event_seals_append_only();
CREATE TRIGGER event_seals_no_truncate BEFORE TRUNCATE ON event_seals
    FOR EACH STATEMENT EXECUTE FUNCTION event_seals_append_only();

-- +goose Down
DROP TABLE event_seals;
DROP FUNCTION event_seals_append_only();
