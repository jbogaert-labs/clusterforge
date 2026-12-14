-- +goose Up
-- Plugin cloudflare (13/12): sinds 13/12 laat de firewall WAN 80/443 naar
-- NPM alleen nog toe vanaf Cloudflare (alias Cloudflare_IPs). Publiceren
-- maakt of controleert daarom een proxied record (oranje wolk) in
-- Cloudflare, en NPM haalt het echte client-IP uit CF-Connecting-IP
-- (set_real_ip_from met de reeksen van Cloudflare, elke dag bijgewerkt).
CREATE TABLE cloudflare_settings (
    id            boolean PRIMARY KEY DEFAULT true CHECK (id),
    -- zone: leeg = het domein van de publicatie (jbogaert.be).
    zone          text NOT NULL DEFAULT '',
    -- record_target: waar een nieuw record naar wijst; leeg = CNAME naar de
    -- zone zelf, een IPv4/IPv6-adres = A/AAAA, anders een CNAME.
    record_target text NOT NULL DEFAULT '',
    realip        boolean NOT NULL DEFAULT true,
    token_enc     bytea,
    token_key_id  text NOT NULL DEFAULT '',
    zone_id       text NOT NULL DEFAULT '',
    ranges_v4     text[] NOT NULL DEFAULT '{}',
    ranges_v6     text[] NOT NULL DEFAULT '{}',
    ranges_at     timestamptz,
    ranges_error  text NOT NULL DEFAULT '',
    records_at    timestamptz,
    updated_at    timestamptz NOT NULL DEFAULT now(),
    updated_by    uuid REFERENCES users (id) ON DELETE SET NULL
);
INSERT INTO cloudflare_settings (id) VALUES (true);

-- Per NPM-node: welke real_ip-config er staat.
CREATE TABLE cloudflare_realip (
    node_id    uuid PRIMARY KEY REFERENCES nodes (id) ON DELETE CASCADE,
    hostname   text NOT NULL DEFAULT '',
    hash       text NOT NULL DEFAULT '',
    state      text NOT NULL DEFAULT '',
    detail     text NOT NULL DEFAULT '',
    checked_at timestamptz NOT NULL DEFAULT now()
);

-- Per gepubliceerde naam: staat hij proxied in Cloudflare.
CREATE TABLE cloudflare_records (
    name        text PRIMARY KEY,
    state       text NOT NULL,
    detail      text NOT NULL DEFAULT '',
    record_type text NOT NULL DEFAULT '',
    content     text NOT NULL DEFAULT '',
    checked_at  timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE cloudflare_records;
DROP TABLE cloudflare_realip;
DROP TABLE cloudflare_settings;
