-- +goose Up
-- Plugin config-back-up (8/12): configuratiebestanden van de nodes via de
-- agent (Proxmox /etc/pve, /etc/network/interfaces, ...) en OPNsense via
-- de API, met versies. De inhoud (tar.gz of config.xml) staat versleuteld
-- met de masterkey; de lijst met bestanden (pad, grootte, rechten en een
-- HMAC van de inhoud) staat leesbaar voor het verschil.
CREATE TABLE configbackup_settings (
    id          boolean PRIMARY KEY DEFAULT true CHECK (id),
    settings    jsonb NOT NULL,
    updated_at  timestamptz NOT NULL DEFAULT now(),
    updated_by  uuid REFERENCES users (id) ON DELETE SET NULL
);

-- Per node: aan/uit en extra paden; de laatste poging.
CREATE TABLE configbackup_nodes (
    node_id     uuid PRIMARY KEY REFERENCES nodes (id) ON DELETE CASCADE,
    enabled     boolean NOT NULL DEFAULT true,
    extra_paths text[] NOT NULL DEFAULT '{}',
    skip_paths  text[] NOT NULL DEFAULT '{}',
    tried_at    timestamptz,
    error       text NOT NULL DEFAULT '',
    failures    integer NOT NULL DEFAULT 0
);

-- OPNsense-firewalls zonder agent: API-adres en sleutel (versleuteld).
CREATE TABLE configbackup_opnsense (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name        text NOT NULL UNIQUE,
    url         text NOT NULL,
    verify_tls  boolean NOT NULL DEFAULT false,
    enabled     boolean NOT NULL DEFAULT true,
    key_id      text NOT NULL,
    secret      bytea NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    tried_at    timestamptz,
    error       text NOT NULL DEFAULT '',
    failures    integer NOT NULL DEFAULT 0
);

CREATE TABLE configbackup_versions (
    id          uuid PRIMARY KEY,
    node_id     uuid REFERENCES nodes (id) ON DELETE CASCADE,
    opnsense_id uuid REFERENCES configbackup_opnsense (id) ON DELETE CASCADE,
    taken_at    timestamptz NOT NULL DEFAULT now(),
    seen_at     timestamptz NOT NULL DEFAULT now(),
    reason      text NOT NULL,
    format      text NOT NULL,
    fingerprint text NOT NULL,
    size        integer NOT NULL,
    files       integer NOT NULL,
    manifest    jsonb NOT NULL,
    pinned      boolean NOT NULL DEFAULT false,
    note        text NOT NULL DEFAULT '',
    key_id      text NOT NULL,
    data        bytea NOT NULL,
    CHECK ((node_id IS NULL) <> (opnsense_id IS NULL))
);
CREATE INDEX configbackup_versions_node ON configbackup_versions (node_id, taken_at DESC);
CREATE INDEX configbackup_versions_opnsense ON configbackup_versions (opnsense_id, taken_at DESC);

-- +goose Down
DROP TABLE configbackup_versions;
DROP TABLE configbackup_opnsense;
DROP TABLE configbackup_nodes;
DROP TABLE configbackup_settings;
