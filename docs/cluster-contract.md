# Cluster contract

A ClusterForge cluster runs internal services next to the apps: etcd and Patroni for PostgreSQL, and SeaweedFS for the file storage of HomeCloud-X. Their APIs are meant for the cluster nodes only. An app container must never reach them. Otherwise one server-side request forgery (SSRF) in the app is enough to read every stored file or rewrite the database configuration.

This page lists what an app running on a ClusterForge cluster can rely on, and what it must not try to reach.

## Ports app containers must not reach

These ports are closed to app containers, both on their own node and on the other nodes of the cluster, including the VIP:

| Port | Service | Why it is closed |
|------|---------|------------------|
| 2379, 2380 | etcd | Holds the PostgreSQL leader and the Patroni configuration; no authentication. |
| 9333, 19333 | SeaweedFS master (HTTP, gRPC) | Volume assignment, collection deletion, cluster changes. |
| 8080, 8081, 18080, 18081 | SeaweedFS volume server (HTTP, gRPC) | Direct read, write and delete of every stored file. |
| 8888, 18888 | SeaweedFS filer (HTTP, gRPC) | The whole file tree. |
| 4567, 4568, 4444 | Galera (replication, IST, SST) | A host that reaches these ports and knows the cluster name can join and receive a full copy of the database. |
| 8428, 8429, 9428 | VictoriaMetrics, trends and VictoriaLogs of the ClusterForge cluster | All metrics and collected logs of the installation. |

## Ports that answer only to the cluster nodes

These internal ports have no login of their own that ClusterForge relies on, so they must not answer to the LAN either, only to the other nodes of the cluster: etcd (2379, 2380), Galera (4567, 4568, 4444), and on the ClusterForge cluster VictoriaMetrics (8428), the trends (8429) and VictoriaLogs (9428). The firewall catalogue marks them *cluster*, and the template `clusterforge` fixes 8428, 8429, 9428, etcd, Patroni and PostgreSQL to the cluster nodes.

On the ClusterForge cluster the three stores also ask for a login (parameter *store_login*, on by default): user `cf` and a password derived from the cluster's secrets, the same on every node. ClusterForge itself uses it through `CF_VICTORIAMETRICS_URL`, `CF_MON_TRENDS_URL` and the monitoring proxy. A Grafana that reads VictoriaMetrics directly needs basic auth with user `cf` and the password from `CF_VICTORIAMETRICS_URL` in `/etc/cf-clusterforge/base.env` on a node, and a firewall rule of its own.

## Ports app containers may reach

| Port | Service | What is allowed |
|------|---------|-----------------|
| 5432 | PostgreSQL | With the app's own database user (`pg_hba` and the firewall allow the container networks of the node). |
| 8008 | Patroni REST API, own node only | Reading (`GET /patroni`, `GET /cluster`) for a status page. Every change needs the REST password and comes only from localhost and cluster members. |

An app reads and writes files through the SeaweedFS mount that ClusterForge bind-mounts into the container, never through the SeaweedFS APIs.

## How ClusterForge enforces it

- **SeaweedFS authentication.** `/etc/seaweedfs/security.toml` on every node sets JWT keys for writing and reading on the volume servers and on the filer HTTP API. A `guard` allows the master and volume admin API only from localhost and the cluster nodes. The keys are the same on every node of a cluster and differ per cluster. `weed mount` and `weed shell` on the node read the same file.
- **Patroni.** `restapi.authentication` with a password, plus `allowlist` (localhost) and `allowlist_include_members`. Changes are accepted only from cluster members that know the password.
- **Firewall on the own node.** The firewall plan opens the ports above only to the cluster members. For the container networks it opens only PostgreSQL and, on HomeCloud-X, the Patroni REST API for reading.
- **Firewall to the other nodes.** Docker masquerades container traffic to another node as the node's own address, so on that node it looks like a cluster member. The scripts `intern-fw-db.sh` (etcd, Patroni) and `intern-fw-seaweedfs.sh` (SeaweedFS) therefore reject, in the `DOCKER-USER` chain, every connection from a Docker bridge to these ports on the cluster nodes and the VIP. A systemd unit sets the rules again after every Docker start.
- **Check per cluster.** *Security → Report* shows a finding of the kind *Cluster contract*:
  - **Critical** when a node runs SeaweedFS (master, volume, filer) without JWT keys;
  - **High** when a firewall plan lets container networks reach one of the closed ports;
  - **Medium** when a firewall plan opens one of the cluster-only ports to the LAN or to everyone.

  Applying the template again sets missing `DOCKER-USER` rules back; that step runs only when the script's `ok` check fails.

## What is not covered yet

- etcd has no authentication of its own. It is protected by the firewall rules above.
- SeaweedFS gRPC (19333, 18080/18081, 18888) has no mutual TLS. It is protected by the firewall rules above.
- Galera group communication and state transfer, and PostgreSQL connections between hosts, are not encrypted. Turning on TLS with a certificate authority per cluster is planned; switching it on in a running Galera cluster needs a rolling restart in a fixed order, so it will come as its own template version.
- Containers in the host network (`network_mode: host`) are not app containers in this sense. They are trusted like the node itself.
