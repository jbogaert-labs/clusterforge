# ClusterForge

ClusterForge manages, monitors, deploys and maintains classic Linux high-availability clusters — Proxmox, Debian/Ubuntu, Keepalived, Galera and Patroni databases, Docker and cron clusters — from one web interface. It is not a Kubernetes clone: it works with the clusters you already have.

![ClusterForge demo](assets/screenshots/demo.gif)

## How it works

- **Server**: one Go binary (`clusterforge-server`) with PostgreSQL, an embedded NATS and VictoriaMetrics for metrics. Runs with Docker Compose on one machine, or as its own HA cluster.
- **Agent**: a small `cf-agent` on every node. It reports metrics and state, runs commands and applies templates. Agents connect to the server over NATS with TLS; no SSH needed.
- **Web interface**: everything is done here. Features outside the core are **plugins** you can switch off.

## Where to start

1. [Install](install.md) the server.
2. Create the first admin account and turn on two-factor authentication.
3. Install the agent on a node (Nodes → Install agent) and connect Proxmox (Settings → Proxmox connection).
4. Roll out a cluster from a template, or adopt an existing one.

See also: [Configuration](configuration.md) · [Backup and restore](backup.md) · [Updating](updating.md) · [Security](security.md) · [FAQ](faq.md) · [Privacy](privacy.md)
