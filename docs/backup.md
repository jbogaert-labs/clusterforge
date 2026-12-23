# Backup and restore

## What to back up

| What | Where | Why |
| --- | --- | --- |
| Database | the `postgres` service | everything: clusters, nodes, settings, history |
| `.env` | `/opt/clusterforge/.env` | **`CF_MASTER_KEY`** and the database password |
| Metrics (optional) | volume `vmdata` | history of graphs; can be rebuilt |

ClusterForge makes a dump every night in `/opt/clusterforge/backups` (`clusterforge-<date>-nightly.dump`) and keeps the last seven. `CF_BACKUP_KEEP` in `.env` changes that number (`0` turns it off) and `CF_BACKUP_DIR` the directory. These dumps are on the same disk as the database and do not contain `.env`: copy both to another machine.

Every update also makes a database dump first. An update from the web interface puts it in `/root/cf-backup`, together with a copy of `.env` and the compose file; running the install line again puts it in `/opt/clusterforge/backups` (`clusterforge-<date>-<time>-before-update.dump`). Both keep the last five.

## Back up by hand

```sh
cd /opt/clusterforge
mkdir -p /root/cf-backup
docker compose exec -T postgres pg_dump -U clusterforge -Fc clusterforge > /root/cf-backup/cf-$(date +%F).dump
cp .env /root/cf-backup/env-$(date +%F)
```

Copy `/root/cf-backup` to another machine. Treat it as secret: it contains the master key.

## Restore

This replaces the whole database. The database is made empty first: restoring over a newer one leaves its newer tables behind, and the server then does not start.

```sh
cd /opt/clusterforge
cp /root/cf-backup/env-<date> .env
docker compose up -d postgres
docker compose stop server backup
docker compose exec -T postgres psql -U clusterforge -d postgres -c 'DROP DATABASE IF EXISTS clusterforge WITH (FORCE)' -c 'CREATE DATABASE clusterforge OWNER clusterforge'
docker compose exec -T postgres pg_restore -U clusterforge -d clusterforge --no-owner --exit-on-error --single-transaction < /root/cf-backup/cf-<date>.dump
docker compose up -d
```

If `pg_restore` gives an error, nothing was restored: do not start the server, and run the last three commands again with another dump.

Restore the same version that made the dump (or newer: the server migrates on start). The master key in `.env` must be the one from when the dump was made, otherwise the stored secrets cannot be read. Agents reconnect by themselves.

## ClusterForge as its own cluster

When ClusterForge runs as its own cluster of three nodes ([HA](ha.md#clusterforge-itself-in-ha)), these are its backups:

| What | Where |
| --- | --- |
| Nightly dumps | `/var/backups/clusterforge-db/clusterforge/*.pgsql.zst` on the data nodes (Databases shows which node) |
| Dumps from before an update | `/var/backups/cf-clusterforge/*.dump` on the node that had the VIP |
| Master key | `/etc/cf-clusterforge/master.key`, on every node |

The dumps stay on the nodes and go along in the Proxmox backup of the node. Keep a copy of the master key outside the cluster.

### Go back to an earlier dump

The cluster works, but the data must go back. On the node with the VIP, as root (copy the dump there first if it is on another node):

```sh
/usr/local/lib/clusterforge/clusterforge-ctl.sh terugzetten /var/backups/cf-clusterforge/<dump>
```

It dumps the current database first, stops the server, restores in one transaction and starts the server again. If the dump cannot be read, the database stays as it was. A `.pgsql.zst` dump needs `zstd` on the node (`apt-get install zstd`).

### The whole cluster is lost

With Proxmox backups of the nodes: restore all three from the same night and start them together. Patroni picks the primary by itself.

Without them, with a dump and the master key:

1. [Install](install.md) ClusterForge on one machine, with the version that made the dump (`CF_VERSION`) or newer.
2. Put the content of `master.key` in `.env` as `CF_MASTER_KEY`.
3. Restore the dump as under [Restore](#restore). For a `.pgsql.zst` dump the restore line is:

    ```sh
    zstd -dc <dump>.pgsql.zst | docker compose exec -T postgres psql -U clusterforge -d clusterforge -v ON_ERROR_STOP=1 --single-transaction
    ```

4. Settings → Address for agents: enter the address of this machine, and point the agents to it.
5. Roll out a new cluster and [migrate](ha.md#clusterforge-itself-in-ha) to it.

Practise this once before you need it, on a machine that the agents cannot reach.

## Your clusters

ClusterForge also checks the backups of the clusters it manages: Back-ups → Verification restores them in a sandbox VM, and the configuration backup plugin keeps versions of `/etc` on every node and of OPNsense.
