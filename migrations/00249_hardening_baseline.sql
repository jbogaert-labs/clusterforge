-- +goose Up
-- Plugin verharding-baseline (13/12): elke agent dwingt de veilige
-- verhardingsregels standaard af en herstelt drift, zonder per node aan te
-- vinken. Een profiel per soort node (lxc, vm, pvehost) of per cluster;
-- zonder rij geldt de ingebouwde standaard (lxc en vm automatisch,
-- Proxmox-hosts alleen als voorstel). PasswordAuthentication no is een
-- aparte opt-in.
CREATE TABLE hardening_baseline (
    -- scope: 'lxc', 'vm', 'pvehost' of 'cluster:<uuid>'.
    scope         text PRIMARY KEY,
    cluster_id    uuid REFERENCES clusters (id) ON DELETE CASCADE,
    mode          text NOT NULL CHECK (mode IN ('auto', 'voorstel', 'uit')),
    ssh           boolean NOT NULL DEFAULT true,
    sysctl        boolean NOT NULL DEFAULT true,
    files         boolean NOT NULL DEFAULT true,
    services      boolean NOT NULL DEFAULT true,
    password_auth boolean NOT NULL DEFAULT false,
    updated_by    uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at    timestamptz NOT NULL DEFAULT now(),
    CHECK ((scope LIKE 'cluster:%') = (cluster_id IS NOT NULL))
);

-- auto: de baseline paste dit toe, niet een beheerder. check_note: wat de
-- automatische SSH-controle (sshd -t, agent bereikbaar, poort 22) zag.
ALTER TABLE security_fix_runs
    ADD COLUMN auto       boolean NOT NULL DEFAULT false,
    ADD COLUMN check_note text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE security_fix_runs DROP COLUMN check_note, DROP COLUMN auto;
DROP TABLE hardening_baseline;
