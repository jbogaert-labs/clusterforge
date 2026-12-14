-- +goose Up
-- Plugin ai-diagnose (Jonas 13/12): een diagnose van het hele systeem met
-- bevindingen in vijf ernstniveaus (info, laag, middel, hoog, kritiek), per
-- bevinding een fix met het exacte commando of de diff en een Ja/Nee-knop.
-- De AI leest alleen; een fix gebeurt pas na Ja, als gewone taak, met een
-- snapshot vooraf en de vangrails (nooit twee clusterleden tegelijk, nooit
-- firewall of SSH, kill-switch). Daarnaast optioneel een cloudmodel
-- (Anthropic) in plaats van de lokale Ollama, met een versleutelde sleutel.

ALTER TABLE ai_settings
    -- De kill-switch: aan = de AI vraagt, stelt voor en voert niets meer uit.
    ADD COLUMN kill_switch     boolean NOT NULL DEFAULT false,
    ADD COLUMN kill_switch_at  timestamptz,
    ADD COLUMN kill_switch_by  uuid REFERENCES users (id) ON DELETE SET NULL,
    -- Het model: de lokale Ollama (standaard) of de API van Anthropic.
    ADD COLUMN provider        text NOT NULL DEFAULT 'ollama' CHECK (provider IN ('ollama', 'anthropic')),
    ADD COLUMN cloud_model     text NOT NULL DEFAULT '',
    -- De API-sleutel, versleuteld met de sleutel van de server; alleen de
    -- laatste 4 tekens zijn ooit te zien.
    ADD COLUMN cloud_key_enc   bytea,
    ADD COLUMN cloud_key_id    text NOT NULL DEFAULT '',
    ADD COLUMN cloud_key_last4 text NOT NULL DEFAULT '';

ALTER TABLE ai_jobs DROP CONSTRAINT ai_jobs_kind_check;
ALTER TABLE ai_jobs ADD CONSTRAINT ai_jobs_kind_check CHECK (kind IN ('ask', 'scan', 'diagnose'));

-- Een diagnose staat bij de scans, met kind = 'diagnose'.
ALTER TABLE ai_scans ADD COLUMN kind text NOT NULL DEFAULT 'scan' CHECK (kind IN ('scan', 'diagnose'));
CREATE INDEX ai_scans_kind_idx ON ai_scans (kind, created_at DESC);

ALTER TABLE ai_actions DROP CONSTRAINT ai_actions_source_check;
ALTER TABLE ai_actions ADD CONSTRAINT ai_actions_source_check CHECK (source IN ('assistant', 'scan', 'api', 'diagnose'));
-- De snapshot vóór een fix (naam en node), of waarom er geen was.
ALTER TABLE ai_actions ADD COLUMN backup jsonb;

ALTER TABLE ai_audit DROP CONSTRAINT ai_audit_source_check;
ALTER TABLE ai_audit ADD CONSTRAINT ai_audit_source_check CHECK (source IN ('assistant', 'scan', 'api', 'gui', 'diagnose'));
-- guard: een vangrail hield een voorstel of fix tegen; killswitch: de
-- kill-switch ging aan of uit.
ALTER TABLE ai_audit DROP CONSTRAINT ai_audit_kind_check;
ALTER TABLE ai_audit ADD CONSTRAINT ai_audit_kind_check CHECK (kind IN ('read', 'model', 'propose', 'execute', 'reject', 'guard', 'killswitch'));

-- +goose Down
DELETE FROM ai_audit WHERE source = 'diagnose' OR kind IN ('guard', 'killswitch');
ALTER TABLE ai_audit DROP CONSTRAINT ai_audit_kind_check;
ALTER TABLE ai_audit ADD CONSTRAINT ai_audit_kind_check CHECK (kind IN ('read', 'model', 'propose', 'execute', 'reject'));
ALTER TABLE ai_audit DROP CONSTRAINT ai_audit_source_check;
ALTER TABLE ai_audit ADD CONSTRAINT ai_audit_source_check CHECK (source IN ('assistant', 'scan', 'api', 'gui'));
ALTER TABLE ai_actions DROP COLUMN backup;
DELETE FROM ai_actions WHERE source = 'diagnose';
ALTER TABLE ai_actions DROP CONSTRAINT ai_actions_source_check;
ALTER TABLE ai_actions ADD CONSTRAINT ai_actions_source_check CHECK (source IN ('assistant', 'scan', 'api'));
DROP INDEX ai_scans_kind_idx;
DELETE FROM ai_scans WHERE kind = 'diagnose';
ALTER TABLE ai_scans DROP COLUMN kind;
DELETE FROM ai_jobs WHERE kind = 'diagnose';
ALTER TABLE ai_jobs DROP CONSTRAINT ai_jobs_kind_check;
ALTER TABLE ai_jobs ADD CONSTRAINT ai_jobs_kind_check CHECK (kind IN ('ask', 'scan'));
ALTER TABLE ai_settings
    DROP COLUMN cloud_key_last4, DROP COLUMN cloud_key_id, DROP COLUMN cloud_key_enc, DROP COLUMN cloud_model,
    DROP COLUMN provider, DROP COLUMN kill_switch_by, DROP COLUMN kill_switch_at, DROP COLUMN kill_switch;
