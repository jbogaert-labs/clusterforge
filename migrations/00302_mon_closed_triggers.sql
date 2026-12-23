-- +goose Up
-- Problems closed by hand (or closed automatically) while their trigger
-- still fired: the trigger opens a new problem only after it was OK once.
-- Kept in the database so a restart, an update or another node does not
-- open the same problem again.
CREATE TABLE mon_closed_triggers (
    trigger_id UUID NOT NULL REFERENCES mon_triggers(id) ON DELETE CASCADE,
    subject_id UUID NOT NULL,
    closed_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (trigger_id, subject_id)
);

-- +goose Down
DROP TABLE mon_closed_triggers;
