-- +goose NO TRANSACTION
-- +goose Up
-- Het logboek zoekt bij elke pagina de verwijderde clusters en nodes op;
-- zonder index las dat de hele tabel events, die nooit kleiner wordt.
-- CONCURRENTLY blokkeert het schrijven van events niet tijdens het maken.
-- An interrupted CONCURRENTLY build leaves an invalid index behind that
-- IF NOT EXISTS would accept on the next attempt: drop it first.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid
               WHERE c.relname = 'events_deleted_idx' AND NOT i.indisvalid) THEN
        DROP INDEX events_deleted_idx;
    END IF;
END
$$;
-- +goose StatementEnd
CREATE INDEX CONCURRENTLY IF NOT EXISTS events_deleted_idx ON events (ts DESC)
    WHERE action IN ('cluster.deleted', 'node.deleted');

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS events_deleted_idx;
