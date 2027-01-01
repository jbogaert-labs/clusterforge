# Watch from outside ClusterForge

When ClusterForge itself is down, it cannot tell you. *Monitoring → Proxies → Watch from outside ClusterForge* lets a few nodes that are not part of ClusterForge keep an eye on it and send the alarm themselves.

## How it works

- Every 30 seconds the agent on a watching node asks ClusterForge `GET /api/v1/health/monitoring`. That answers 200 when the server, its database, NATS and the monitoring work. Otherwise it answers 503 and says in one word what does not work.
- Without a good answer for the set time (5 minutes by default) the node posts the alarm straight to your notification channels, with the reason (see [What the alarm says](#what-the-alarm-says)). It repeats the alarm every hour by default while the outage lasts.
- After two good answers in a row it sends *ClusterForge works again*.
- When a channel does not accept the message, the node tries again at the next check.

The nodes have ready-made messages, so they need nothing of ClusterForge during the outage. The server updates them within a minute when a channel or setting changes.

## What the alarm says

A server that is down says nothing, but a server that answers and does not work knows why. The alarm names the cause, not what follows from it: a database that only reads also stops the rounds of the monitoring, and the alarm then says read-only.

| Reason in the alarm | State in the answer | What is the matter |
| --- | --- | --- |
| the server is not reachable | no answer | The server, its node or the network between them is down. |
| the server cannot reach its database | `database` | The server runs but gets no answer from PostgreSQL. |
| the database takes no changes (read-only) | `read_only` | The database cluster lost its majority or its primary. ClusterForge still shows everything but refuses every change, and the monitoring cannot save a problem, so it cannot alert itself. |
| NATS does not work, so the agents cannot reach the server | `nats` | The built-in NATS server does not run, or the server is not connected to it. Nothing an agent measures comes in and no task runs on a node, while the web interface looks fine. |
| writing to the database fails | `write_failed` | Reading works and a write does not: usually a full or hanging disk under the database. The server tries one write per half minute at most, however many nodes ask. |
| the monitoring stands still | `stalled` | No server ran a monitoring round for five minutes. |
| the server returns an error | anything else | Another answer than 200, such as a proxy in front of ClusterForge that does not reach it. |

A watching node needs the agent of this release to name the four states in the middle. With an older agent it still sends the alarm for them, as *the server returns an error*.

NATS that is down is the one case ClusterForge also reports itself, because the engine keeps running without it: the template *ClusterForge zelfbewaking* raises the problem *NATS van ClusterForge werkt niet* (item `cf.mon.nats.down`) after three minutes. The proxy that falls silent with it stays below that problem.

## Choosing nodes

- Choose two nodes on different Proxmox hosts, and not on the host that carries ClusterForge. The list shows the host of every node.
- Nodes of ClusterForge itself cannot keep watch.
- The agent must be up to date (agent protocol 75).
- With two nodes you can get the alarm twice. On ntfy the second message replaces the first.

Press **Test** on a node to let it check ClusterForge and send a test message to every channel by itself.

## What to know

- The nodes keep the address and token of the chosen channels in `/var/lib/clusterforge/watch.json`, readable by root only. Choose nodes you trust with them, or a separate channel.
- Mail channels cannot be used: they need ClusterForge to send.
- Quiet hours, mutes and the hourly limit do not apply to these alarms.
- When a whole site loses power or its internet connection, the watching nodes there cannot send anything either. Keep the dead man's switch on a public ntfy server for that: ntfy sends that alarm when ClusterForge stops renewing it.

### The dead man's switch on a public server

*Monitoring → Noise → Settings* sets which ntfy channels carry the switch; without a choice every ntfy channel does. To use a public server for the switch and nothing else:

1. Add a channel for it under *Settings → Notifications*, with a topic nobody can guess, and choose *Nothing by itself* as its level. It then only gets what an alert action sends there and the dead man's switch.
2. Choose that channel for the switch, with or without your own.
3. Leave it out of your alert actions. An alert action without channels sends to every channel, this one included: choose the channels of each action by name.

The public server sees the text of the alarm: that ClusterForge stopped, the time, and the name of the server that ran the last round.

The item `cf.watch.paths` counts the ways an alarm about ClusterForge itself can go out: watching nodes that answered lately plus the ntfy channels with the dead man's switch. The template *ClusterForge zelf (HA)* raises a problem when there are none.

## API

| Method | Path | |
| --- | --- | --- |
| `GET`, `PUT` | `/api/v1/monitor/watch` | read or change the nodes, channels and times |
| `POST` | `/api/v1/monitor/watch/{nodeId}/test` | test from a node |
| `GET` | `/api/v1/health/monitoring` | what the nodes read; needs no session |

The first two are for administrators.
