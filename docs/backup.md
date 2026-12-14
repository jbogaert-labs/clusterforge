# Backup and restore

## What to back up

| What | Where | Why |
| --- | --- | --- |
| Database | the `postgres` service | everything: clusters, nodes, settings, history |
| `.env` | `/opt/clusterforge/.env` | **`CF_MASTER_KEY`** and the database password |
| Metrics (optional) | volume `vmdata` | history of graphs; can be rebuilt |

Every update (web interface or `install.sh update`) already makes a database dump and a copy of `.env` and the compose file in `/root/cf-backup` and keeps the last five.

## Back up by hand

```sh
cd /opt/clusterforge
mkdir -p /root/cf-backup
docker compose exec -T postgres pg_dump -U clusterforge -Fc clusterforge > /root/cf-backup/cf-$(date +%F).dump
cp .env /root/cf-backup/env-$(date +%F)
```

Copy `/root/cf-backup` to another machine. Treat it as secret: it contains the master key.

## Restore

```sh
cd /opt/clusterforge
cp /root/cf-backup/env-<date> .env
docker compose up -d postgres
docker compose stop server
docker compose exec -T postgres pg_restore -U clusterforge -d clusterforge --clean --if-exists < /root/cf-backup/cf-<date>.dump
docker compose up -d
```

Restore the same version that made the dump (or newer: the server migrates on start). Agents reconnect by themselves.

## Your clusters

ClusterForge also checks the backups of the clusters it manages: Back-ups → Verification restores them in a sandbox VM, and the configuration backup plugin keeps versions of `/etc` on every node and of OPNsense.
