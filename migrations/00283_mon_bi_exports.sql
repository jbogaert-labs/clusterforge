-- +goose Up
-- Scheduled exports of the monitoring BI tables as CSV or Parquet files.
-- The files live in the database so every server node of a cluster can
-- serve them; each export keeps its last few files.
CREATE TABLE mon_bi_exports (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name        text NOT NULL UNIQUE,
    table_name  text NOT NULL CHECK (table_name IN ('Hosts', 'Items', 'Problems', 'HourlyTrends', 'DailyTrends')),
    format      text NOT NULL CHECK (format IN ('csv', 'parquet')),
    schedule    text NOT NULL CHECK (schedule IN ('hourly', 'daily', 'weekly')),
    filter      text NOT NULL DEFAULT '',
    keep        int  NOT NULL DEFAULT 14 CHECK (keep BETWEEN 1 AND 100),
    enabled     boolean NOT NULL DEFAULT true,
    created_at  timestamptz NOT NULL DEFAULT now(),
    next_run_at timestamptz,
    last_run_at timestamptz,
    last_error  text NOT NULL DEFAULT ''
);

CREATE TABLE mon_bi_export_files (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    export_id  uuid NOT NULL REFERENCES mon_bi_exports (id) ON DELETE CASCADE,
    name       text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    period_from timestamptz,
    period_to  timestamptz,
    rows       int NOT NULL,
    size       int NOT NULL,
    content    bytea NOT NULL
);
CREATE INDEX mon_bi_export_files_export ON mon_bi_export_files (export_id, created_at DESC);

-- +goose Down
DROP TABLE mon_bi_export_files;
DROP TABLE mon_bi_exports;
