-- +goose Up
-- Backlog 17: een regel van Wat moet ik doen tijdelijk wegzetten. Ze komt
-- vanzelf terug na until, of eerder als er meer bij komt dan count.
CREATE TABLE attention_snoozes (
    item_id    text PRIMARY KEY,
    title      text NOT NULL,
    count      integer NOT NULL,
    reason     text NOT NULL,
    until      timestamptz NOT NULL,
    created_by uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE attention_snoozes;
