-- +goose Up
-- Messages a channel did not accept, to be sent again. A row goes when the
-- channel accepts it, after the last attempt, or when the problem is over.
CREATE TABLE notify_retries (
    id         bigserial PRIMARY KEY,
    channel_id text        NOT NULL,
    ref        text        NOT NULL DEFAULT '',
    event      text        NOT NULL,
    message    jsonb       NOT NULL,
    attempts   int         NOT NULL DEFAULT 0,
    first_at   timestamptz NOT NULL,
    next_at    timestamptz NOT NULL
);
CREATE INDEX notify_retries_next ON notify_retries (next_at);

-- +goose Down
DROP TABLE notify_retries;
