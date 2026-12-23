-- +goose Up
-- Notifications that still have to be sent. A round saves them together
-- with how far it read the events, and each goes when it was handled. A
-- server that stops or loses the database in between loses nothing.
CREATE TABLE notify_outbox (
    id         bigserial PRIMARY KEY,
    -- What the message is about, as in notify_retries.
    ref        text        NOT NULL DEFAULT '',
    message    jsonb       NOT NULL,
    -- The server that is sending it keeps claimed_at fresh.
    claimed_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE notify_outbox;
