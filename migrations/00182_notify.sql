-- +goose Up
-- Meldingen van ClusterForge zelf (incidenten, mislukte taken, certificaten)
-- naar ntfy, Discord, Slack, Telegram of een webhook. Eén rij. De kanalen
-- staan zonder geheim in channels; adressen en tokens versleuteld in
-- channels_enc. cursor is het laatste event dat de lus bekeek.
CREATE TABLE notify_settings (
    id            int PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    channels      jsonb NOT NULL DEFAULT '[]',
    channels_enc  bytea,
    key_id        text NOT NULL DEFAULT '',
    rules         jsonb NOT NULL DEFAULT '{}',
    cursor        bigint NOT NULL DEFAULT 0,
    certs_sent_on date,
    updated_at    timestamptz NOT NULL DEFAULT now(),
    updated_by    uuid REFERENCES users (id) ON DELETE SET NULL
);
INSERT INTO notify_settings (id) VALUES (1);

-- +goose Down
DROP TABLE notify_settings;
