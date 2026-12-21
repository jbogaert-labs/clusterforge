-- +goose Up
-- Hosts with the lightweight monitoring agent (Windows): the agent signs in
-- with a key of its own host. Only the SHA-256 of the key is kept.
CREATE TABLE mon_agent_keys (
    host_id       uuid PRIMARY KEY REFERENCES mon_hosts (id) ON DELETE CASCADE,
    key_hash      text NOT NULL UNIQUE,
    key_hint      text NOT NULL,
    created_by    text NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL DEFAULT now(),
    last_seen_at  timestamptz,
    last_address  text NOT NULL DEFAULT '',
    agent_version text NOT NULL DEFAULT '',
    os            text NOT NULL DEFAULT '',
    hostname      text NOT NULL DEFAULT ''
);

-- PowerShell scripts for the Windows monitoring agent.
ALTER TABLE mon_scripts DROP CONSTRAINT mon_scripts_interpreter_check;
ALTER TABLE mon_scripts ADD CONSTRAINT mon_scripts_interpreter_check
    CHECK (interpreter IN ('sh', 'bash', 'python3', 'node', 'powershell'));

-- +goose Down
DELETE FROM mon_scripts WHERE interpreter = 'powershell';
ALTER TABLE mon_scripts DROP CONSTRAINT mon_scripts_interpreter_check;
ALTER TABLE mon_scripts ADD CONSTRAINT mon_scripts_interpreter_check
    CHECK (interpreter IN ('sh', 'bash', 'python3', 'node'));
DROP TABLE mon_agent_keys;
