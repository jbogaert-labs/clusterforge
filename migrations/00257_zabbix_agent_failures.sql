-- +goose Up
-- Test 19/12: "Zabbix-agent toepassen" op kali en pikaosz4 mislukte elk
-- halfuur opnieuw met dezelfde fout. ClusterForge onthoudt nu met welke
-- instellingen (hash) het mislukte en hoe vaak na elkaar; automatisch
-- toepassen stopt na twee keer tot de instellingen, de sleutel of het
-- script veranderen. Met de hand toepassen kan altijd.
ALTER TABLE zabbix_agent_nodes
    ADD COLUMN apply_failed_hash text NOT NULL DEFAULT '',
    ADD COLUMN apply_failures integer NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE zabbix_agent_nodes
    DROP COLUMN apply_failed_hash,
    DROP COLUMN apply_failures;
