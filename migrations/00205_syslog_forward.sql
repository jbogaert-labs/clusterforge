-- +goose Up
-- Backlog 27: het logboek doorsturen naar syslog (RFC 5424 over TCP of
-- TLS) voor een SIEM. cursor is het id van het laatst verstuurde event;
-- één rij, die de server die stuurt even vastzet.
CREATE TABLE syslog_forward (
    id           boolean PRIMARY KEY DEFAULT true CHECK (id),
    enabled      boolean NOT NULL DEFAULT false,
    address      text NOT NULL DEFAULT '',
    use_tls      boolean NOT NULL DEFAULT true,
    ca_pem       text NOT NULL DEFAULT '',
    facility     integer NOT NULL DEFAULT 16 CHECK (facility BETWEEN 0 AND 23),
    cursor       bigint NOT NULL DEFAULT 0,
    sent_total   bigint NOT NULL DEFAULT 0,
    last_sent_at timestamptz,
    last_error   text NOT NULL DEFAULT '',
    last_error_at timestamptz,
    updated_at   timestamptz NOT NULL DEFAULT now()
);
INSERT INTO syslog_forward (id) VALUES (true);

-- +goose Down
DROP TABLE syslog_forward;
