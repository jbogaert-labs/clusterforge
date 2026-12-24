-- +goose Up
-- The website checks that ClusterForge made for the names it publishes
-- through NPM (plugin publicatiecheck). One row per published name, kept
-- when the host of the check is removed: a check that an administrator took
-- away must not come back by itself. A name that already had a check of its
-- own gets a row without a host and is left alone.
CREATE TABLE mon_publication_checks (
    domain       text PRIMARY KEY CHECK (domain <> ''),
    host_id      uuid REFERENCES mon_hosts (id) ON DELETE SET NULL,
    -- The address ClusterForge gave the check: while the host still has it,
    -- it follows the publication from http to https and back.
    url          text NOT NULL DEFAULT '',
    -- The publication stood behind an access list of NPM when ClusterForge
    -- last looked: the check then counts 401 and 403 as an answer. It
    -- follows the access list while the host has the codes it was given.
    guarded      boolean NOT NULL DEFAULT false,
    -- The publication was on when ClusterForge last looked. The host is
    -- switched when this changes, not while it stays the same, so a host
    -- that an administrator switched by hand keeps its state.
    published    boolean NOT NULL DEFAULT true,
    -- ClusterForge switched the host off because the publication went off
    -- or away, and switches it on again when the publication is back. An
    -- administrator who switches the host clears this.
    switched_off boolean NOT NULL DEFAULT false,
    created_at   timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE mon_publication_checks;
