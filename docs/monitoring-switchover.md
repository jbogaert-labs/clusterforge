# Switching over from Zabbix

*Monitoring → Configuration → Switchover* compares, per host, what Zabbix and ClusterForge see, and moves hosts from mode *Zabbix* to *Zabbix and CF* to *CF only* (one by one, per cluster or per host group), with an undo.

## When is a host ready

A host is ready for *CF only* when:

- ClusterForge already checks it itself (mode *Zabbix and CF*),
- ClusterForge has values from the last 15 minutes, and
- no open Zabbix problem is left that ClusterForge does not see.

## Mapping table

Zabbix and ClusterForge name the same problem differently, for example `Linux: High CPU utilization (over 90% for 5m)` against `CPU hoog`. Problems with the same name match on their own; for the rest, add a rule to the mapping table on the same page:

| Zabbix problem | ClusterForge problem |
| --- | --- |
| `Linux: High CPU utilization (over * for 5m)` | `CPU*` |
| `Linux: FS [*]: Space is critically low*` | `* schijf bijna vol` |
| `*: cf-agent.service has been restarted` | *does not count* |

- `*` stands for any text (a host name, a mount point, a number). Case and repeated spaces do not count.
- A rule pairs a Zabbix problem with an open ClusterForge problem on the same host that matches its pattern. Each ClusterForge problem pairs with one Zabbix problem.
- A rule marked *does not count* says the Zabbix problem needs no ClusterForge counterpart: it no longer holds the host back.
- When several rules match a Zabbix problem, the most specific (longest) pattern goes first.

On a Zabbix-only problem in the comparison, **Map** opens the form with a pattern already filled in (the host name and numbers replaced by `*`) and the ClusterForge-only problems of that host to pick from; **Does not count** adds an ignore rule in one click.

## Information problems

Zabbix problems of severity *information* or *not classified* (such as a service that was restarted) never hold a host back. They stay visible in the comparison, marked as not counting.

## API

| Method | Path | |
| --- | --- | --- |
| `POST` | `/api/v1/monitor/switchover/compare` | compare a selection of hosts |
| `POST` | `/api/v1/monitor/switchover` | switch modes (or `undo`, `dry_run`) |
| `GET`, `POST` | `/api/v1/monitor/switchover/maps` | list or add mapping rules |
| `PUT`, `DELETE` | `/api/v1/monitor/switchover/maps/{id}` | change or remove a rule |

All of these are for administrators.
