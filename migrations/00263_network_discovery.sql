-- +goose Up
-- Plugin network-discovery (monitoring plan step 11): the devices the
-- firewalls see in their networks (ARP, NDP, DHCP leases and an optional
-- ping sweep), with first and last seen, and the result of each scan.

-- One device per firewall, MAC address and interface: a host with a leg in
-- two VLANs has two rows. known marks a device someone accepted; a new MAC,
-- or a known MAC on an interface where it never was, stays unknown until
-- then.
CREATE TABLE mon_net_devices (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    firewall   text NOT NULL,
    mac        text NOT NULL,
    interface  text NOT NULL DEFAULT '',
    ip         text NOT NULL DEFAULT '',
    vlan       integer,
    cidr       text NOT NULL DEFAULT '',
    vendor     text NOT NULL DEFAULT '',
    hostname   text NOT NULL DEFAULT '',
    sources    text[] NOT NULL DEFAULT '{}',
    first_seen timestamptz NOT NULL DEFAULT now(),
    last_seen  timestamptz NOT NULL DEFAULT now(),
    known      boolean NOT NULL DEFAULT false,
    name       text NOT NULL DEFAULT '',
    note       text NOT NULL DEFAULT '',
    node_id    uuid REFERENCES nodes (id) ON DELETE SET NULL,
    UNIQUE (firewall, mac, interface)
);
CREATE INDEX mon_net_devices_last_seen ON mon_net_devices (last_seen);
CREATE INDEX mon_net_devices_mac ON mon_net_devices (mac);

-- The last scan per firewall: when, how many devices, the IP conflicts it
-- found (one IP, several MAC addresses), the networks of the firewall and
-- the error if it failed.
CREATE TABLE mon_net_scans (
    firewall   text PRIMARY KEY,
    node_id    uuid,
    scanned_at timestamptz NOT NULL DEFAULT now(),
    devices    integer NOT NULL DEFAULT 0,
    conflicts  jsonb NOT NULL DEFAULT '[]',
    nets       jsonb NOT NULL DEFAULT '[]',
    error      text NOT NULL DEFAULT ''
);

-- +goose Down
DROP TABLE mon_net_scans;
DROP TABLE mon_net_devices;
