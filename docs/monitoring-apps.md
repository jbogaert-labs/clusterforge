# Monitoring your applications

ClusterForge ships a monitoring template for every application it deploys. The template checks what users notice: does the application run, does it answer healthy, and is there a recent backup.

| Template | Link to | Checks |
| --- | --- | --- |
| *ClusterForge homepage*, *Vault-X*, *cssthema* | the cluster of the application | API, worker, health answer and what it says about its parts, answer through the VIP, backup |
| *ClusterForge media* | the cluster of the media platform | API on the node with the VIP, health answer and what it says about its parts, answer through the VIP |
| *ClusterForge AI-verslag* | the machine it runs on | web service and alert watcher, answer and speed of the API, the scheduled jobs, Ollama and its models |
| *ClusterForge zelf (HA)* | the ClusterForge cluster | ClusterForge itself |

The cluster templates bring *ClusterForge Linux-node* and *ClusterForge database* along, so one link is enough.

The templates keep the name they were shipped with, because hosts and clusters are linked to that name. The apps themselves have new names since: homepage is LabBeacon, cssthema is LookForge, media is HomeCloud-X and AI-verslag is LabSentry.

## What raises an alarm

- **No node answers healthy.** The application cannot be reached. This is the most severe alarm.
- **Cannot be reached through the VIP.** No node gets an answer through the VIP of the cluster for three minutes, while at least one node answers healthy on its own address. Also the most severe alarm. See [Through the VIP](#through-the-vip).
- **Not running on the node with the VIP**, for the API or the worker. A standby node may stand still.
- **The worker runs where it should not**: on a node without the VIP for five minutes, or on more than one node at once, which makes background tasks run twice. A failover in progress does not count.
- **Runs, but does not answer healthy** on one node for five minutes.
- **The health answer says what is wrong** on one node for five minutes: the database, the migrations, Redis or the shared storage. See [What the health answer says](#what-the-health-answer-says).
- **Backup failed**, or **no backup in the last 26 hours** on any node. A node that skips the backup on purpose because it is a standby does not count. Change the limit with the macro `{$APP.BACKUP.AGE.MAX}`, in seconds.

The two base templates add these for every cluster:

- **Keepalived is in FAULT** on a node: a check fails or the interface is gone, so the node cannot take over the VIP.
- **The VIP of the database is not on the Patroni leader** for five minutes: the applications reach a node that may not write.
- **A nightly database dump failed, is too old or is missing.** This is about the dumps ClusterForge makes itself.
- **Nodes cannot write to SeaweedFS and read back**, on a media cluster. Every node writes a small file to every volume server, reads it back and removes it, every five minutes. It warns after two failures in a row; the item gives the node and the reason.

## What the health answer says

The health page of an application does more than answer 200 or 503: it names the parts it checked. The agent reads that answer once a minute, also when its status is an error, and the template makes an item of every part. A part that is wrong for five minutes raises its own problem, and the alert shows what the application reports.

| Application | Health page | Parts with a rule of their own |
| --- | --- | --- |
| Homepage | `/api/healthz` | a restart that is needed (warning, after a quarter of an hour) |
| Vault-X | `/health/ready` | the database, the migrations |
| cssthema | `/readyz` | the database, Redis |
| Media | `/health/ready` | the database, the shared storage |

| Alarm | Severity | When |
| --- | --- | --- |
| *bereikt zijn database niet* (cannot reach its database) | Average | The application on this node cannot use its database. Look at the problems of the database first; when the database is fine, this node cannot reach it: the network, the firewall or the password |
| *De migraties van Vault-X zijn niet in orde* (the migrations are not in order) | Average | The schema of the database belongs to another version than the code that runs, for example after an update that stopped halfway |
| *cssthema bereikt Redis niet* (cannot reach Redis) | Average | The Redis of the node itself does not answer the application |
| *Media bereikt de gedeelde opslag niet* (cannot reach the shared storage) | Average | The platform cannot read the folder with the files. *geen antwoord* is a mount that hangs, *fout* with a number a mount that is gone |
| *Homepage vraagt een herstart* (asks for a restart) | Warning | A new version has been ready for a quarter of an hour while the old one still runs |
| *De gezondheidscontrole meldt een fout* (the health check reports an error) | Average | The answer says that something is wrong, and none of the rules above says what. The alert shows the state and, where the answer lists its checks, every check with its result. That is how a check the template does not know yet still names itself |

Each of these looks at five minutes of answers, the restart at a quarter of an hour.

One cause gives one alert on a node. The rule for an answer that is not healthy waits behind the rules above, and the rule for the answer as a whole waits behind the rules for the database, the migrations, Redis and the storage. A problem that waits is in the list and sends no alert; when the problem it waits for recovers and it is still there, it alerts after all. On the node with the VIP they weigh heavier, as every problem there does (one step, unless the settings of the monitoring say otherwise).

When the application does not answer at all, the parts are empty and say nothing: the rule for the answer itself reports that.

## Through the VIP

The health checks above ask every node on its own address. Users come in on the VIP, so every node also asks the health page there, on port 80, once a minute (`cf.http.vip`). *is via de VIP niet bereikbaar* (cannot be reached through the VIP, disaster) opens when no node has got an answer for three minutes while at least one node is healthy on its own address:

- the VIP is on no node,
- the web server does not listen on the VIP, or
- the node with the VIP is not healthy and does not give the VIP up.

Any answer of the web server counts as reachable, also a redirect or a refusal: what the application says is judged on the node itself. No answer (0) and an error of the server (500 and higher, such as the 502 of a web server whose application is down) do not count. The problem stays open until a node gets an answer again, also when the last healthy node fails in the meantime. It closes as well when no node asks any more.

When no node is healthy at all, *antwoordt op geen enkele node gezond* (does not answer healthy on any node) reports that and this rule does not open, so an application that fails everywhere at once gives one alarm.

The nodes ask this themselves, from inside the network of the cluster. Whether the VIP can also be reached from outside is watched by the plugin *VIP van buiten bereikbaar* (VIP reachable from outside).

The agent only asks an address that keepalived on that node is configured for. The VIP is the template parameter `vip` of the cluster, or else the only VIP the cluster has. In a cluster with several VIPs and no such parameter the item shows *does not apply*.

## AI-verslag

AI-verslag runs on one machine, so its template watches that machine instead of a cluster:

- **Not running** or **does not answer** (high): the web service is stopped, or `/api/app/ping` gives no 200 for five minutes.
- **Slow** (warning): the API takes more than `{$AIV.WEB.SLOW}` milliseconds (3000) to answer, for ten minutes.
- **The alert watcher is not running** (high): syslog and SNMP traps are no longer processed.
- **A job is not scheduled** (average): the timer of the analysis, the insight, the worker or the snapshot to GitHub is off.
- **A job has not run for too long** (average): the timer is on, but no run ended for longer than the macro of that job allows. The alert shows how long.
- **A run failed** (warning).
- **Ollama is not running**, **does not answer** or **has no models** (average): without a model AI-verslag cannot analyse anything.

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
| `cf.http.local.body[port,path,any]` | the answer whatever its status, so also the page that explains a 503; empty when nothing answers. Make dependent items of it with a JSONPath step and the error handler *custom value*, so a field that is missing gives an empty value instead of a failed check |
| `cf.http.vip[{CLUSTER.VIP},port,path]` | HTTP status of a page asked on the VIP of the cluster, from the node; 0 when nothing answers. Redirects are not followed. *Does not apply* on a node whose keepalived does not know that address |
| `cf.unit.age[unit]` | seconds since the last run of a systemd unit ended, with success or not. Negative when no run ended since the machine started: then it is the time since that start. *Does not apply* where the unit does not exist |
| `cf.unit.age[unit,timestamp]` | the same for another timestamp of the unit, such as `ActiveEnterTimestamp` (how long a service runs) or `InactiveExitTimestamp` (when the last run started); only the properties systemd calls `...Timestamp` |
| `cf.file.age[pattern]` | seconds since the newest file that matches; empty files do not count; -1 without one |
| `cf.keepalived.state[instance]` | `MASTER`, `BACKUP` or `FAULT` |
| `cf.seaweed.roundtrip` | `ok`, or the reason |
| `cf.db.vip.misplaced` | 1 when the database VIP and the leader are apart |
| `cf.db.dump.bad`, `.missing`, `.age`, `.list` | the nightly dumps of the cluster |

`cf.http.local`, `cf.file.age`, `cf.keepalived.state` and `cf.seaweed.roundtrip` need an agent of protocol 75; `cf.http.local.time`, `cf.http.local.body` and `cf.unit.age` a newer one still, and `cf.http.vip` and the third parameter of `cf.http.local.body` the newest. On an older agent a key it does not know shows *does not apply* and asks for the update; `cf.http.local.body` with `any` then only gives the answers with a status in the 200s.

`{CLUSTER.VIP}` in the key of an item is the main VIP of the cluster of the host: the template parameter `vip`, or else the only VIP of the cluster. It works in agent items and in the checks a monitoring proxy does, such as `http.status[http://{CLUSTER.VIP}/]`, and also inside a macro of the host. On a host outside a cluster, and in a cluster without a main VIP, such an item shows *does not apply*.

`cf.unit.age` counts on the monotonic clock, as systemd does next to the time of day, so setting the clock does not make a job look old or new. A rule for "this job has not run for too long" compares both signs: `min(/host/cf.unit.age[backup.service],10m)>{$MAX} or max(/host/cf.unit.age[backup.service],10m)<-{$MAX}`. `cf.seaweed.roundtrip` also needs a media platform template that installs the round-trip check; until then it shows *does not apply*.
