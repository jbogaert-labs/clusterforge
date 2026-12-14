-- +goose Up
-- AI-CVE-check (plugin ai-diagnose, Jonas 13/12): elke nacht weegt de AI
-- de open kwetsbaarheden (apt, images, app-mappen, pentest, netwerkscan):
-- uitbuitbaar in deze opstelling, prioriteit in vijf niveaus en een
-- fixvoorstel. Een fix gebeurt pas na een klik op Oplossen.

ALTER TABLE ai_settings
    -- De nachtelijke CVE-check (standaard aan) en het uur (servertijd).
    ADD COLUMN cve_nightly boolean NOT NULL DEFAULT true,
    ADD COLUMN cve_hour    integer NOT NULL DEFAULT 2 CHECK (cve_hour BETWEEN 0 AND 23);

ALTER TABLE ai_jobs DROP CONSTRAINT ai_jobs_kind_check;
ALTER TABLE ai_jobs ADD CONSTRAINT ai_jobs_kind_check CHECK (kind IN ('ask', 'scan', 'diagnose', 'cve'));

ALTER TABLE ai_actions DROP CONSTRAINT ai_actions_source_check;
ALTER TABLE ai_actions ADD CONSTRAINT ai_actions_source_check CHECK (source IN ('assistant', 'scan', 'api', 'diagnose', 'cve'));

ALTER TABLE ai_audit DROP CONSTRAINT ai_audit_source_check;
ALTER TABLE ai_audit ADD CONSTRAINT ai_audit_source_check CHECK (source IN ('assistant', 'scan', 'api', 'gui', 'diagnose', 'cve'));

-- Het advies van de AI per bevinding van Kwetsbaarheden. digest is een
-- vingerafdruk van de bevinding: verandert ze, dan weegt de AI ze opnieuw.
CREATE TABLE ai_cve_notes (
    finding_id   uuid PRIMARY KEY REFERENCES security_findings (id) ON DELETE CASCADE,
    digest       text NOT NULL,
    priority     text NOT NULL CHECK (priority IN ('kritiek', 'hoog', 'middel', 'laag', 'info')),
    exploitable  text NOT NULL CHECK (exploitable IN ('ja', 'nee', 'onbekend')),
    reason       text NOT NULL DEFAULT '',
    fix_kind     text NOT NULL CHECK (fix_kind IN ('apt', 'image', 'config', 'niets')),
    fix          text NOT NULL DEFAULT '',
    command      text NOT NULL DEFAULT '',
    model        text NOT NULL DEFAULT '',
    job_id       uuid REFERENCES ai_jobs (id) ON DELETE SET NULL,
    action_id    uuid REFERENCES ai_actions (id) ON DELETE SET NULL,
    analyzed_at  timestamptz NOT NULL DEFAULT now(),
    notified_at  timestamptz
);
CREATE INDEX ai_cve_notes_priority_idx ON ai_cve_notes (priority);

-- +goose Down
DROP TABLE ai_cve_notes;
DELETE FROM ai_audit WHERE source = 'cve';
ALTER TABLE ai_audit DROP CONSTRAINT ai_audit_source_check;
ALTER TABLE ai_audit ADD CONSTRAINT ai_audit_source_check CHECK (source IN ('assistant', 'scan', 'api', 'gui', 'diagnose'));
DELETE FROM ai_actions WHERE source = 'cve';
ALTER TABLE ai_actions DROP CONSTRAINT ai_actions_source_check;
ALTER TABLE ai_actions ADD CONSTRAINT ai_actions_source_check CHECK (source IN ('assistant', 'scan', 'api', 'diagnose'));
DELETE FROM ai_jobs WHERE kind = 'cve';
ALTER TABLE ai_jobs DROP CONSTRAINT ai_jobs_kind_check;
ALTER TABLE ai_jobs ADD CONSTRAINT ai_jobs_kind_check CHECK (kind IN ('ask', 'scan', 'diagnose'));
ALTER TABLE ai_settings DROP COLUMN cve_hour, DROP COLUMN cve_nightly;
