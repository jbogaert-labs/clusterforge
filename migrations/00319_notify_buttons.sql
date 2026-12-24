-- +goose Up
-- Buttons in a notification (plugin meldknoppen): acknowledge a problem,
-- keep its reminders quiet for an hour, or start its remedy, from the
-- phone. snoozed_until is that hour: until then no step or reminder of an
-- alert action goes out for the problem. button says a remedy may be
-- started with a button in the notification, which works without signing
-- in; an administrator turns it on per remedy. notify_button_uses holds the
-- buttons that were pressed, so each works once. via says where a run of a
-- remedy was started when nobody was signed in: the button of a
-- notification and the channel it was in.
ALTER TABLE mon_problems ADD COLUMN snoozed_until timestamptz;
ALTER TABLE mon_remedies ADD COLUMN button boolean NOT NULL DEFAULT false;
ALTER TABLE mon_remedy_runs ADD COLUMN via text NOT NULL DEFAULT '';
CREATE TABLE notify_button_uses (
    id         text PRIMARY KEY,
    used_at    timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL
);
CREATE INDEX notify_button_uses_expires ON notify_button_uses (expires_at);

-- +goose Down
DROP TABLE notify_button_uses;
ALTER TABLE mon_remedy_runs DROP COLUMN via;
ALTER TABLE mon_remedies DROP COLUMN button;
ALTER TABLE mon_problems DROP COLUMN snoozed_until;
