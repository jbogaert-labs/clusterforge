-- +goose Up
-- Zabbix-templates per app (plugin zabbixtemplates, 7/12): een pakket is een
-- Zabbix-template met de UserParameters, scripts en een collector die erbij
-- horen. ClusterForge importeert de template via de Zabbix-API, zet de
-- bestanden via de agent op de nodes die erbij horen en koppelt de template
-- aan hun host. Ingebouwde pakketten (zoals clusterforge) staan in de code;
-- hier staat dan alleen hun stand (aan/uit, extra variabelen).
CREATE TABLE zabbix_packs (
    key               text PRIMARY KEY,
    name              text NOT NULL DEFAULT '',
    description       text NOT NULL DEFAULT '',
    builtin           boolean NOT NULL DEFAULT false,
    enabled           boolean NOT NULL DEFAULT true,
    deleted           boolean NOT NULL DEFAULT false,
    template_yaml     text NOT NULL DEFAULT '',
    cluster_templates text[] NOT NULL DEFAULT '{}',
    userparams        text NOT NULL DEFAULT '',
    files             jsonb NOT NULL DEFAULT '[]',
    collector         text NOT NULL DEFAULT '',
    collect_every     integer NOT NULL DEFAULT 30,
    conf              text NOT NULL DEFAULT '',
    match_all         boolean NOT NULL DEFAULT false,
    match_templates   text[] NOT NULL DEFAULT '{}',
    match_clusters    uuid[] NOT NULL DEFAULT '{}',
    host_group        text NOT NULL DEFAULT '',
    imported_hash     text NOT NULL DEFAULT '',
    imported_at       timestamptz,
    import_error      text NOT NULL DEFAULT '',
    updated_by        uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at        timestamptz NOT NULL DEFAULT now()
);

-- Per node: wat er staat. files zijn de bestanden die bij het weghalen weg moeten.
CREATE TABLE zabbix_pack_nodes (
    pack_key      text NOT NULL REFERENCES zabbix_packs (key) ON DELETE CASCADE,
    node_id       uuid NOT NULL REFERENCES nodes (id) ON DELETE CASCADE,
    applied_hash  text NOT NULL DEFAULT '',
    applied_at    timestamptz,
    agent         boolean NOT NULL DEFAULT false,
    server_files  text[] NOT NULL DEFAULT '{}',
    templates     text[] NOT NULL DEFAULT '{}',
    job_id        uuid REFERENCES jobs (id) ON DELETE SET NULL,
    error         text NOT NULL DEFAULT '',
    failed_at     timestamptz,
    PRIMARY KEY (pack_key, node_id)
);

-- Hulphost per cluster (zonder agent) voor de clustertemplate.
CREATE TABLE zabbix_pack_hosts (
    pack_key     text NOT NULL REFERENCES zabbix_packs (key) ON DELETE CASCADE,
    cluster_id   uuid NOT NULL REFERENCES clusters (id) ON DELETE CASCADE,
    host         text NOT NULL DEFAULT '',
    host_id      text NOT NULL DEFAULT '',
    applied_hash text NOT NULL DEFAULT '',
    error        text NOT NULL DEFAULT '',
    updated_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (pack_key, cluster_id)
);

-- +goose Down
DROP TABLE zabbix_pack_hosts;
DROP TABLE zabbix_pack_nodes;
DROP TABLE zabbix_packs;
