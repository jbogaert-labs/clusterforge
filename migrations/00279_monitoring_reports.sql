-- +goose Up
-- Scheduled reports of the monitoring plugin: an availability, top
-- problems or services report over the last week or month, sent through
-- the notification channels on a fixed day and hour.
CREATE TABLE mon_reports (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name         text NOT NULL UNIQUE CHECK (name <> ''),
    kind         text NOT NULL CHECK (kind IN ('availability', 'top', 'services')),
    period       text NOT NULL DEFAULT 'week' CHECK (period IN ('week', 'month')),
    -- Weekday 0-6 (Sunday = 0) for a weekly report; a monthly report goes
    -- on the first day of the month.
    weekday      integer NOT NULL DEFAULT 1 CHECK (weekday BETWEEN 0 AND 6),
    hour         integer NOT NULL DEFAULT 8 CHECK (hour BETWEEN 0 AND 23),
    min_severity integer NOT NULL DEFAULT 2 CHECK (min_severity BETWEEN 0 AND 5),
    host_tags    jsonb NOT NULL DEFAULT '[]',
    channels     text[] NOT NULL DEFAULT '{}',
    enabled      boolean NOT NULL DEFAULT true,
    last_sent_at timestamptz,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE mon_reports;
