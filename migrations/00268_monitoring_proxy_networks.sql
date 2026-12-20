-- +goose Up
-- Proxy per host by network: each proxy reports the networks it sits in,
-- and a host goes to a proxy in its own network when there is one, so a
-- check does not cross a firewall it does not need to. proxy_network is
-- the network that decided it ('' = spread over all proxies).
ALTER TABLE mon_proxies ADD COLUMN networks text[] NOT NULL DEFAULT '{}';
ALTER TABLE mon_hosts ADD COLUMN proxy_network text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE mon_hosts DROP COLUMN proxy_network;
ALTER TABLE mon_proxies DROP COLUMN networks;
