-- +goose Up
-- Plugin monitoring, phase 1 PR 3: proxies on the ClusterForge nodes.
-- Every host that ClusterForge checks itself (mode both or cf) gets a proxy.
-- proxy_fixed keeps a proxy chosen by hand; otherwise the server spreads
-- the hosts over the proxies that are alive and moves them when one stops.
ALTER TABLE mon_hosts
    ADD COLUMN proxy text REFERENCES mon_proxies (name) ON DELETE SET NULL,
    ADD COLUMN proxy_fixed boolean NOT NULL DEFAULT false;

-- Where the proxy writes logs to (its own VictoriaLogs) and whether it was
-- reachable the last time; the proxy reports it in its hello.
ALTER TABLE mon_proxies
    ADD COLUMN address text NOT NULL DEFAULT '',
    ADD COLUMN logs_ok boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE mon_proxies DROP COLUMN logs_ok, DROP COLUMN address;
ALTER TABLE mon_hosts DROP COLUMN proxy_fixed, DROP COLUMN proxy;
