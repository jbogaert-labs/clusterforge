# Database monitoring

The template *ClusterForge database* watches MariaDB (Galera) and PostgreSQL (Patroni) on the nodes with the ClusterForge agent. The templates of the applications bring it along. Another cluster with a database that ClusterForge put there, such as Authentik, Home Assistant, Zabbix or a cluster you added a database to, has no such template: there the plugin [Monitoring in the cluster template](monitoring-cluster-template.md) links it to the cluster, or you do. Link it yourself to a database node or to its role when ClusterForge did not roll the database out. It brings *ClusterForge etcd* for the etcd of Patroni. A node may run both databases: every item only applies where its database is.

## Where the numbers come from

| Source | Items | What it says |
| --- | --- | --- |
| The measurements the agent sends with its metrics | `cf.db.*` | Whether each database answers, connections, lag, timeline, cache and, for Galera, the state of the node |
| The REST API of Patroni on the node | `cf.patroni[...]` | What Patroni does with PostgreSQL: its state, a pause, a restart that waits, what a replica receives |
| PostgreSQL itself, through its socket with one fixed query | `cf.postgresql[...]` | What is stuck: the oldest open transaction, deadlocks, transaction ids |
| The dumps ClusterForge makes at night | `cf.db.dump.*` | Databases with a failed, old or missing dump |
| etcd on the node | `cf.etcd[...]` | Whether the store of Patroni has its majority |

The agent never reads a row of a table and takes no free SQL: only the catalog and the statistics of the database.

## Rules per node

| Rule | Severity | When |
| --- | --- | --- |
| *Database antwoordt niet* (database does not answer) | High | A database on the node has not answered for 3 minutes |
| *Bijna alle databaseverbindingen in gebruik* (nearly all connections in use) | Average | Above `{$DB.CONN.PUSED.MAX}` percent of the maximum for 5 minutes |
| *Replica loopt achter* (replica lags) | Average | More than `{$DB.LAG.MAX}` seconds behind for 5 minutes |
| *Replica ontvangt geen wijzigingen* (replica receives no changes) | High | PostgreSQL runs on the replica, and it has received nothing from the leader for 10 minutes |
| *Patroni antwoordt niet* (Patroni does not answer) | Average | The service of Patroni runs and its REST API has been silent for 3 minutes |
| *PostgreSQL wacht op een herstart* (PostgreSQL waits for a restart) | Information | A changed setting has been waiting for a restart for an hour |
| *Transactie staat lang open* (transaction open for a long time) | Warning | The oldest open transaction is older than `{$DB.TRANSACTION.AGE.MAX}` seconds |
| *Deadlocks in PostgreSQL* | Warning | More than `{$DB.DEADLOCKS.MAX}` deadlocks in the last hour |
| *Transactie-ID's van PostgreSQL raken op* (running out of transaction ids) | Average | More than `{$DB.XID.PUSED.MAX}` percent of the ids are in use |
| *Weinig leesopdrachten uit de cache* (few reads from the cache) | Information | Below `{$DB.CACHE.HIT.MIN}` percent for 30 minutes |
| *Galera-node niet gesynchroniseerd* (Galera node not synced) | High | Not synced for 3 minutes |
| *Galera-cluster te klein* (Galera cluster too small) | Average | The node sees fewer than `{$GALERA.SIZE.MIN}` nodes for 3 minutes |
| *Galera pauzeert schrijven* (Galera pauses writes) | Warning | Flow control above `{$GALERA.FLOW.MAX}` percent of the time for 10 minutes |
| *etcd-lid is niet gezond* (etcd member is not healthy) | Average | The member has no leader or does not reach the majority for 3 minutes |
| *De database van etcd raakt vol* (the etcd database fills up) | Average | Above `{$ETCD.DB.PUSED.MAX}` percent of its quota for 15 minutes |
| *etcd wisselt vaak van leider* (etcd keeps changing its leader) | Warning | `{$ETCD.LEADER.CHANGES.MAX}` leader changes or more in an hour |

On a node with MariaDB and PostgreSQL, *Database antwoordt niet* opens as soon as one of the two stops answering; the item `cf.db.down` names which.

## Rules per cluster

These rules look at all nodes of the cluster together and raise one problem for the cluster.

| Rule | Severity | When |
| --- | --- | --- |
| *Meer dan één primaire database (split-brain)* (more than one primary) | Disaster | Two nodes accept writes |
| *Geen primaire database in het cluster* (no primary) | High | Patroni chose no leader while a database answers |
| *VIP van de database staat niet bij de Patroni-leider* (the VIP is not on the leader) | High | For 5 minutes the VIP is on a node that may not write, or nowhere |
| *Replica op een andere timeline dan de leider* (replica on another timeline) | High | After a failover a replica stays on an older timeline for 5 minutes |
| *Patroni staat op pauze* (Patroni is paused) | Warning | The cluster has been in maintenance mode for an hour, so there is no failover |
| *Databasedump mislukt of te oud* (dump failed or too old) | Average | The last dump of a database failed or is older than 26 hours |
| *Database zonder dump* (database without a dump) | Warning | A database has no good dump yet |
| *etcd werkt niet: geen enkel lid is gezond* (etcd is down) | Disaster | No member of etcd answers healthy for 3 minutes |
| *etcd mist een lid* (etcd misses a member) | Average | A member has been unreachable for the others for 5 minutes |

## What an alert shows

An alert names what you would otherwise look up first:

- *Database antwoordt niet* shows which database, and for PostgreSQL what Patroni says: `PostgreSQL; Patroni: start failed`. While a replica is rebuilt it reads `PostgreSQL; Patroni: creating replica`.
- *Transactie staat lang open* shows for how long and whose it is: `2h 14m; shop@orders (idle in transaction), app worker, 10.42.0.7, pid 4711`. A prepared transaction that nobody finished shows as `shop@orders (prepared), gid tx-42`. A dump (`pg_dump`) does not count: it is one long transaction by design.
- *PostgreSQL wacht op een herstart* names the settings with their old and new value, when Patroni gives them: `max_connections (100 -> 300)`.
- *Deadlocks in PostgreSQL* shows the number in the last hour.

## What to do

- **A transaction that stays open.** While it is open PostgreSQL removes no old rows and it holds locks other queries wait for. A session that stays *idle in transaction* is nearly always a bug in the app. End it with `SELECT pg_terminate_backend(<pid>)` when it does not end by itself.
- **A replica that receives nothing.** The measured lag stays zero, because nothing arrives that could wait. Usually the leader already removed the WAL the replica still needed: rebuild it with a Patroni reinit. ClusterForge does that itself when the replica repair is on.
- **Transaction ids.** PostgreSQL numbers every transaction and has to release old numbers with `VACUUM` before the counter wraps around. A high share means that has not worked for a long time: a transaction or a replication slot that stays open, or autovacuum that is off. `SELECT datname, age(datfrozenxid) FROM pg_database ORDER BY 2 DESC` names the oldest database.
- **A restart that waits.** Restart the nodes one by one through ClusterForge, the replicas first, at a quiet moment.
- **A paused cluster.** `patronictl resume` turns the failover back on.

## When an item does not apply

The items of Patroni do not apply on a node without Patroni, those of PostgreSQL not on a node without PostgreSQL, and those of Galera not on PostgreSQL. They also stay out of it while the service itself is stopped: the rule *draait niet* (does not run) of *ClusterForge Linux-node* reports a stopped service, so one cause gives one alert. Some items only apply to one role: only a replica receives changes, and only the primary reports the transaction ids, since a replica has the same numbers.

## Settings

Set a macro on the template for every database node, or on a host for that node only.

| Macro | Default | What |
| --- | --- | --- |
| `{$DB.CONN.PUSED.MAX}` | 80 | Open connections as a percentage of the maximum |
| `{$DB.LAG.MAX}` | 30 | Seconds a replica may lag |
| `{$DB.CACHE.HIT.MIN}` | 90 | Lowest share of reads from the cache, in percent |
| `{$DB.TRANSACTION.AGE.MAX}` | 3600 | Seconds a transaction in PostgreSQL may stay open |
| `{$DB.DEADLOCKS.MAX}` | 0 | Deadlocks in an hour that raise no alert yet |
| `{$DB.XID.PUSED.MAX}` | 50 | Transaction ids in use, in percent |
| `{$GALERA.SIZE.MIN}` | 3 | Nodes in the Galera cluster |
| `{$GALERA.FLOW.MAX}` | 10 | Percent of the time Galera may pause writes |
| `{$ETCD.DB.PUSED.MAX}` | 80 | Size of the etcd database as a percentage of its quota (on *ClusterForge etcd*) |
| `{$ETCD.LEADER.CHANGES.MAX}` | 3 | Leader changes of etcd in an hour (on *ClusterForge etcd*) |

## Agent version

The items `cf.patroni[...]` and `cf.postgresql[...]` need an agent of the version that introduced them. An older agent answers that the key asks for a newer agent; update the agents under *Nodes*. The details of open transactions, deadlocks and transaction ids are there for PostgreSQL only.
