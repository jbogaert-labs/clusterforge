-- +goose Up
-- SSD-slijtage (testronde 30/11, punt 15): de schijven van de
-- Proxmox-hosts met hun SMART-uitslag en verbruikte levensduur, en per dag
-- één meting voor de trend.
CREATE TABLE disk_wear (
    node_id        uuid NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    -- disk_key is het serienummer, of het pad als er geen is.
    disk_key       text NOT NULL,
    devpath        text NOT NULL,
    model          text NOT NULL DEFAULT '',
    serial         text NOT NULL DEFAULT '',
    disk_type      text NOT NULL DEFAULT '',
    size_bytes     bigint NOT NULL DEFAULT 0,
    health         text NOT NULL DEFAULT '',
    -- used_pct: verbruikte levensduur (100 - wearout van Proxmox); NULL bij
    -- een HDD of als SMART het niet zegt.
    used_pct       integer,
    -- alerted_pct: de hoogste drempel (70, 80, 90) waarvoor al een melding
    -- ging; health_alerted: SMART-fout al gemeld.
    alerted_pct    integer NOT NULL DEFAULT 0,
    health_alerted boolean NOT NULL DEFAULT false,
    read_at        timestamptz NOT NULL,
    PRIMARY KEY (node_id, disk_key)
);

CREATE TABLE disk_wear_history (
    node_id  uuid NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    disk_key text NOT NULL,
    day      date NOT NULL,
    used_pct integer NOT NULL,
    PRIMARY KEY (node_id, disk_key, day)
);

-- +goose Down
DROP TABLE disk_wear_history;
DROP TABLE disk_wear;
