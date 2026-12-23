# Monitoring your applications

ClusterForge ships a monitoring template for every application it deploys. The template checks what users notice: does the application run, does it answer healthy, and is there a recent backup.

| Template | Link to | Checks |
| --- | --- | --- |
| *ClusterForge homepage* (LabBeacon), *Vault-X*, *cssthema* (LookForge) | the cluster of the application | API, worker, health answer, backup |
| *ClusterForge media* (HomeCloud-X) | the cluster of HomeCloud-X | API on the node with the VIP, health answer |
| *ClusterForge AI-verslag* (LabSentry) | the machine it runs on | web service and alert watcher, answer and speed of the API, the scheduled jobs, Ollama and its models |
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

## LabSentry

LabSentry runs on one machine, so its template watches that machine instead of a cluster:

- **Not running** or **does not answer** (high): the web service is stopped, or `/api/app/ping` gives no 200 for five minutes.
- **Slow** (warning): the API takes more than `{$AIV.WEB.SLOW}` milliseconds (3000) to answer, for ten minutes.
- **The alert watcher is not running** (high): syslog and SNMP traps are no longer processed.
- **A job is not scheduled** (average): the timer of the analysis, the insight, the worker or the snapshot to GitHub is off.
- **A job has not run for too long** (average): the timer is on, but no run ended for longer than the macro of that job allows. The alert shows how long.
- **A run failed** (warning).
- **Ollama is not running**, **does not answer** or **has no models** (average): without a model LabSentry cannot analyse anything.

| Macro | Default | Job |
| --- | --- | --- |
| `{$AIV.RUN.MAXAGE}` | 8400 | the analysis, every hour |
| `{$AIV.INZICHT.MAXAGE}` | 1800 | the insight, every 10 minutes |
| `{$AIV.WERKER.MAXAGE}` | 2400 | the worker, every 5 minutes |
| `{$AIV.GITHUB.MAXAGE}` | 93600 | the snapshot to GitHub, every night |

The limits are in seconds without a run that ended, and leave room for the longest run each job is allowed. The count is from the end of the last run, or from the start of the machine when no run ended since: a machine that just started gives no alarm, a job that never runs after that does.

The worker, the alert watcher and the snapshot to GitHub are not part of every installation. Where systemd does not know the unit, or it is masked, their rules keep silent and the age of the job shows *does not apply*.

## Items for your own templates

| Item | Value |
| --- | --- |
| `cf.http.local[port,path]` | HTTP status of a service on the node itself; 0 when it does not answer |
| `cf.http.local.time[port,path]` | milliseconds until the answer of that page was read (at most its first 64 KiB), whatever its status; no value when nothing answers |
| `cf.http.local.body[port,path]` | the answer itself, up to 64 KiB, for a status in the 200s; add a JSONPath step to take one field or to count a list |
| `cf.unit.age[unit]` | seconds since the last run of a systemd unit ended, with success or not. Negative when no run ended since the machine started: then it is the time since that start. *Does not apply* where the unit does not exist |
| `cf.unit.age[unit,timestamp]` | the same for another timestamp of the unit, such as `ActiveEnterTimestamp` (how long a service runs) or `InactiveExitTimestamp` (when the last run started); only the properties systemd calls `...Timestamp` |
| `cf.file.age[pattern]` | seconds since the newest file that matches; empty files do not count; -1 without one |
| `cf.keepalived.state[instance]` | `MASTER`, `BACKUP` or `FAULT` |
| `cf.seaweed.roundtrip` | `ok`, or the reason |
| `cf.db.vip.misplaced` | 1 when the database VIP and the leader are apart |
| `cf.db.dump.bad`, `.missing`, `.age`, `.list` | the nightly dumps of the cluster |

`cf.http.local`, `cf.file.age`, `cf.keepalived.state` and `cf.seaweed.roundtrip` need an agent of protocol 75; `cf.http.local.time`, `cf.http.local.body` and `cf.unit.age` a newer one still. On an older agent they show *does not apply* and ask for the update.

`cf.unit.age` counts on the monotonic clock, as systemd does next to the time of day, so setting the clock does not make a job look old or new. A rule for "this job has not run for too long" compares both signs: `min(/host/cf.unit.age[backup.service],10m)>{$MAX} or max(/host/cf.unit.age[backup.service],10m)<-{$MAX}`. `cf.seaweed.roundtrip` also needs a HomeCloud-X template that installs the round-trip check; until then it shows *does not apply*.
