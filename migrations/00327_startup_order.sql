-- +goose Up
-- The start order of the guests of a Proxmox host (plugin opstartvolgorde).
-- startup is the value from the configuration of the guest, such as
-- order=2,up=30, and empty without one. The round that reads the guest
-- configurations fills it. NULL is "not read yet": the rows from before this
-- migration, until that round comes by (within some ten minutes). Without
-- that difference the page would propose an order for a guest that already
-- has one.
ALTER TABLE proxmox_guest_config ADD COLUMN startup text;

-- A guest whose place an administrator fixed: first on its host, or left
-- alone. A guest without a row gets its place from the dependencies.
CREATE TABLE startup_order_pins (
    connection_id uuid NOT NULL REFERENCES proxmox_connections (id) ON DELETE CASCADE,
    vmid          integer NOT NULL,
    pin           text NOT NULL CHECK (pin IN ('first', 'keep')),
    updated_by    uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (connection_id, vmid)
);

-- How long Proxmox waits after a guest that others wait for.
CREATE TABLE startup_order_settings (
    singleton     boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    delay_seconds integer NOT NULL CHECK (delay_seconds BETWEEN 0 AND 600),
    updated_by    uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at    timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE startup_order_settings;
DROP TABLE startup_order_pins;
ALTER TABLE proxmox_guest_config DROP COLUMN startup;
