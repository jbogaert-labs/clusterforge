-- +goose Up
-- Bug 7/12: in een LXC is de load die van de Proxmox-host. De agent stuurt
-- daar de CPU-druk van de eigen cgroup mee (cpu.pressure, some avg10 in
-- procent); de load-gate bij Toepassen gebruikt die in plaats van de load.
ALTER TABLE node_status ADD COLUMN cpu_pressure real;

-- +goose Down
ALTER TABLE node_status DROP COLUMN cpu_pressure;
