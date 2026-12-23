-- +goose Up
-- The house style of this installation: an accent colour, a logo and a
-- background image, set by an administrator and the same for everyone.
-- One row; without it ClusterForge looks as it always did. In the database
-- so that every node of a cluster shows the same and a backup keeps it.
CREATE TABLE branding (
    id              boolean PRIMARY KEY DEFAULT true CHECK (id),
    accent          text CHECK (accent ~ '^#[0-9a-f]{6}$'),
    logo            bytea,
    logo_type       text,
    background      bytea,
    background_type text,
    background_on   boolean NOT NULL DEFAULT false,
    updated_by      uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at      timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE branding;
