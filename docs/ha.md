# Clusters & high availability

## App clusters

ClusterForge rolls out and manages **3-node app clusters** on Proxmox containers or VMs (or on Linux machines you already have):

- **Keepalived** gives the cluster a shared virtual IP (VIP) that moves to a healthy node within seconds.
- **Databases** run on the same nodes: **PostgreSQL with Patroni** (and etcd) or **MariaDB with Galera**, each with its own database VIP that always points at the node that accepts writes. A failover loses no confirmed writes; a replica that falls behind is rebuilt automatically (with a backup first).
- **Database manager** (Databases → Database manager) is an SQL console for these databases. The agents of the data nodes agree on who runs a query (the Synced node with the VIP, or the primary), that node runs it, and after a write the others confirm they have the change. Each node shows a live log. Read-only by default; writes are for administrators and go into the audit log.
- **Templates** (Templates → Roll out) describe the whole cluster: packages, containers, config files, firewall needs and health checks. **Drift** shows where a node no longer matches; **Apply** brings it back, node by node with the VIP owner last.
- **Failover tests** (Tests) stop keepalived or a database on purpose and measure how long the VIP needs to move.

Requirements per node: see [Installation](install.md#requirements) for the server itself; app nodes need what the app needs, plus about 150–250 MB RAM for PostgreSQL/Patroni.

## ClusterForge itself in HA

You can run ClusterForge on its own 3-node cluster with a shared VIP:

1. Install ClusterForge on one machine first ([Installation](install.md)) and put the agent on that machine too (Nodes → Install agent).
2. Templates → **ClusterForge itself (HA)**: roll it out on three new containers, with a free VIP for the web interface and a free VIP for the database. PostgreSQL (Patroni) comes with it; VictoriaMetrics runs on every node.
3. Settings → ClusterForge itself → **Migrate to its own cluster**: pick the cluster and confirm. The task dumps the database, the VIP node takes over the dump, master key, settings and metrics, all agents switch to the VIP (each agent tests the new address first and falls back if it does not work) and the old server stops. Its data and the dump stay where they were, as a way back.

Updates of ClusterForge in HA roll node by node from Settings → ClusterForge itself; see [Updating](updating.md#clusterforge-as-its-own-cluster).
