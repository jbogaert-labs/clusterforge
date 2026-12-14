-- +goose Up
-- Dienst plat (testronde 30/11): sinds wanneer een VM of container in zijn
-- huidige status staat, zodat ClusterForge ziet dat een container met
-- onboot=1 al langer dan een kwartier uit staat. Bestaande rijen tellen
-- vanaf nu.
ALTER TABLE proxmox_resources ADD COLUMN status_since timestamptz NOT NULL DEFAULT now();

-- Wat de meldingen al als "plat" gestuurd hebben, zodat elke storing één
-- melding geeft (en één als ze voorbij is), ook met twee servers.
ALTER TABLE notify_settings ADD COLUMN down_sent text[] NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE notify_settings DROP COLUMN down_sent;
ALTER TABLE proxmox_resources DROP COLUMN status_since;
