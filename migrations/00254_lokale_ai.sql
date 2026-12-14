-- +goose Up
-- Lokale AI (plugin lokale-ai, Jonas 13/12): de geheimen van Lokale AI (zoals
-- LAI_OIDC_CLIENT_SECRET), per cluster versleuteld met de masterkey.
-- ClusterForge toont alleen de laatste 4 tekens en zet ze als
-- /etc/cf-lokale-ai/secrets.env (0600) op de host; lokale-ai-ctl.sh zet ze in
-- /etc/lokale-ai.env. Nooit in een logboek, event of op een opdrachtregel.
CREATE TABLE lokaleai_secrets (
    cluster_id  uuid NOT NULL REFERENCES clusters (id) ON DELETE CASCADE,
    name        text NOT NULL CHECK (name ~ '^LAI_[A-Z0-9_]{1,60}$'),
    value_enc   bytea NOT NULL,
    key_id      text NOT NULL,
    last4       text NOT NULL,
    updated_at  timestamptz NOT NULL DEFAULT now(),
    updated_by  uuid REFERENCES users (id) ON DELETE SET NULL,
    PRIMARY KEY (cluster_id, name)
);

-- Wanneer de geheimen voor het laatst op de host stonden, en de laatste
-- fout (zonder waarden).
CREATE TABLE lokaleai_hosts (
    cluster_id  uuid PRIMARY KEY REFERENCES clusters (id) ON DELETE CASCADE,
    pushed_at   timestamptz,
    digest      text NOT NULL DEFAULT '',
    error       text NOT NULL DEFAULT '',
    checked_at  timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE lokaleai_hosts;
DROP TABLE lokaleai_secrets;
