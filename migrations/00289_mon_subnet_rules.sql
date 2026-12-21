-- +goose Up
-- Discovery per subnet: a rule scans an IPv4 network through a monitoring
-- proxy (ping, TCP ports, SNMP) on an interval, keeps what answers, and can
-- add what it finds as hosts with the matching templates.
CREATE TABLE mon_subnet_rules (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name             text NOT NULL UNIQUE CHECK (name <> ''),
    cidr             text NOT NULL,
    exclude          text[] NOT NULL DEFAULT '{}',
    proxy            text NOT NULL DEFAULT '',
    interval_minutes integer NOT NULL DEFAULT 60 CHECK (interval_minutes BETWEEN 5 AND 10080),
    ports            integer[] NOT NULL DEFAULT '{}',
    snmp             jsonb,
    add_hosts        boolean NOT NULL DEFAULT false,
    tags             jsonb NOT NULL DEFAULT '[]',
    disable_after_days integer NOT NULL DEFAULT 0 CHECK (disable_after_days BETWEEN 0 AND 365),
    enabled          boolean NOT NULL DEFAULT true,
    last_run_at      timestamptz,
    last_proxy       text NOT NULL DEFAULT '',
    last_error       text NOT NULL DEFAULT '',
    last_took_ms     double precision NOT NULL DEFAULT 0,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now()
);

-- What a rule found, per address.
CREATE TABLE mon_subnet_found (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    rule_id     uuid NOT NULL REFERENCES mon_subnet_rules (id) ON DELETE CASCADE,
    ip          text NOT NULL,
    dns         text NOT NULL DEFAULT '',
    icmp        boolean NOT NULL DEFAULT false,
    ports       integer[] NOT NULL DEFAULT '{}',
    snmp_name   text NOT NULL DEFAULT '',
    snmp_descr  text NOT NULL DEFAULT '',
    snmp_oid    text NOT NULL DEFAULT '',
    first_seen  timestamptz NOT NULL DEFAULT now(),
    last_seen   timestamptz NOT NULL DEFAULT now(),
    up          boolean NOT NULL DEFAULT true,
    host_id     uuid REFERENCES mon_hosts (id) ON DELETE SET NULL,
    UNIQUE (rule_id, ip)
);

-- +goose Down
DROP TABLE mon_subnet_found;
DROP TABLE mon_subnet_rules;
