-- +goose Up
-- Plugin beveiligingsupdates (13/12): per cluster een automatische
-- rolling-ronde die alleen de pakketten met een open, oplosbare CVE
-- bijwerkt (nooit alle leden tegelijk; KEV-pakketten meteen, de rest in het
-- updatevenster). Proxmox-hosts alleen als voorstel; OPNsense en TrueNAS
-- nooit. Op media-clusters ook de Docker-images.
CREATE TABLE security_update_settings (
    id            boolean PRIMARY KEY DEFAULT true CHECK (id),
    -- kev_now: KEV-pakketten meteen, niet pas in het venster.
    kev_now       boolean NOT NULL DEFAULT true,
    -- docker_media: op clusters met de template media-platform in het
    -- venster ook de Docker-images bijwerken (en oude opruimen).
    docker_media  boolean NOT NULL DEFAULT true,
    updated_by    uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at    timestamptz NOT NULL DEFAULT now()
);

-- De laatste ronde per groep: 'cluster:<uuid>' of 'node:<uuid>'.
CREATE TABLE security_update_runs (
    group_key   text PRIMARY KEY,
    started_at  timestamptz NOT NULL,
    job_id      uuid REFERENCES jobs (id) ON DELETE SET NULL,
    kev         boolean NOT NULL DEFAULT false,
    packages    text[] NOT NULL DEFAULT '{}',
    docker      boolean NOT NULL DEFAULT false,
    note        text NOT NULL DEFAULT ''
);

-- +goose Down
DROP TABLE security_update_runs;
DROP TABLE security_update_settings;
