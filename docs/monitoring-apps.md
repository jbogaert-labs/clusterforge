# Monitoring your applications

ClusterForge ships a monitoring template for every application it deploys. The template checks what users notice: does the application run, does it answer healthy, and is there a recent backup.

| Template | Link to | Checks |
| --- | --- | --- |
| *ClusterForge homepage* (LabBeacon), *Vault-X*, *cssthema* (LookForge) | the cluster of the application | API, worker, health answer, backup |
| *ClusterForge media* (HomeCloud-X) | the cluster of HomeCloud-X | API on the node with the VIP, health answer |
| *ClusterForge AI-verslag* (LabSentry) | the machine it runs on | web service, API answer, schedule, last runs, Ollama |
| *ClusterForge zelf (HA)* | the ClusterForge cluster | ClusterForge itself |

The templates keep the name they were shipped with, because hosts and clusters are linked to that name; the app is between brackets.

The cluster templates bring *ClusterForge Linux-node* and *ClusterForge database* along, so one link is enough.

## What raises an alarm

- **No node answers healthy.** The application cannot be reached. This is the most severe alarm.
- **Not running on the node with the VIP**, for the API or the worker. A standby node may stand still.
- **The worker runs where it should not**: on a node without the VIP for five minutes, or on more than one node at once, which makes background tasks run twice. A failover in progress does not count.
- **Runs, but does not answer healthy** on one node for five minutes.
- **Backup failed**, or **no backup in the last 26 hours** on any node. A node that skips the backup on purpose because it is a standby does not count. Change the limit with the macro `{$APP.BACKUP.AGE.MAX}`, in seconds.

The two base templates add these for every cluster:

- **Keepalived is in FAULT** on a node: a check fails or the interface is gone, so the node cannot take over the VIP.
- **The VIP of the database is not on the Patroni leader** for five minutes: the applications reach a node that may not write.
- **A nightly database dump failed, is too old or is missing.** This is about the dumps ClusterForge makes itself.
- **Nodes cannot write to SeaweedFS and read back**, on a HomeCloud-X cluster. Every node writes a small file to every volume server, reads it back and removes it, every five minutes. It warns after two failures in a row; the item gives the node and the reason.

## Items for your own templates

| Item | Value |
| --- | --- |
| `cf.http.local[port,path]` | HTTP status of a service on the node itself; 0 when it does not answer |
| `cf.file.age[pattern]` | seconds since the newest file that matches; empty files do not count; -1 without one |
| `cf.keepalived.state[instance]` | `MASTER`, `BACKUP` or `FAULT` |
| `cf.seaweed.roundtrip` | `ok`, or the reason |
| `cf.db.vip.misplaced` | 1 when the database VIP and the leader are apart |
| `cf.db.dump.bad`, `.missing`, `.age`, `.list` | the nightly dumps of the cluster |

The first four need an up-to-date agent (protocol 75). On an older agent they show *does not apply* and ask for the update. `cf.seaweed.roundtrip` also needs a HomeCloud-X template that installs the round-trip check; until then it shows *does not apply*.
