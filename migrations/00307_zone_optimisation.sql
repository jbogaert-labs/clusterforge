-- +goose Up
-- Zone optimisation plugin: reads the security settings of the public DNS
-- zone at its provider, proposes per item, applies only after approval and
-- keeps the previous value of every change so it can be reverted.
CREATE TABLE zoneopt_settings (
    id            boolean PRIMARY KEY DEFAULT true CHECK (id),
    provider      text NOT NULL DEFAULT 'cloudflare',
    -- zone: empty = the domain of the publication.
    zone          text NOT NULL DEFAULT '',
    token_enc     bytea,
    token_key_id  text NOT NULL DEFAULT '',
    zone_id       text NOT NULL DEFAULT '',
    -- Certificate authorities allowed in CAA (issue and issuewild).
    caa_issuers   text[] NOT NULL DEFAULT '{letsencrypt.org}',
    -- Optional mailbox for aggregate DMARC reports.
    dmarc_report  text NOT NULL DEFAULT '',
    scan          jsonb NOT NULL DEFAULT '[]',
    scan_zone     text NOT NULL DEFAULT '',
    scan_error    text NOT NULL DEFAULT '',
    scanned_at    timestamptz,
    updated_at    timestamptz NOT NULL DEFAULT now(),
    updated_by    uuid REFERENCES users (id) ON DELETE SET NULL
);
INSERT INTO zoneopt_settings (id) VALUES (true);

-- Every applied item, with what it was before, for revert and verification.
CREATE TABLE zoneopt_changes (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    provider      text NOT NULL,
    zone          text NOT NULL,
    item          text NOT NULL,
    current_value text NOT NULL DEFAULT '',
    new_value     text NOT NULL DEFAULT '',
    before        jsonb NOT NULL DEFAULT '{}',
    after         jsonb NOT NULL DEFAULT '{}',
    applied_at    timestamptz NOT NULL DEFAULT now(),
    applied_by    uuid REFERENCES users (id) ON DELETE SET NULL,
    -- pending, ok or failed
    verify_state  text NOT NULL DEFAULT 'pending',
    verify_detail text[] NOT NULL DEFAULT '{}',
    verified_at   timestamptz,
    reverted_at   timestamptz,
    reverted_by   uuid REFERENCES users (id) ON DELETE SET NULL
);
CREATE INDEX zoneopt_changes_applied ON zoneopt_changes (applied_at DESC);

-- +goose Down
DROP TABLE zoneopt_changes;
DROP TABLE zoneopt_settings;
