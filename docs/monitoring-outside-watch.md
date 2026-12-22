# Watch from outside ClusterForge

When ClusterForge itself is down, it cannot tell you. *Monitoring → Proxies → Watch from outside ClusterForge* lets a few nodes that are not part of ClusterForge keep an eye on it and send the alarm themselves.

## How it works

- Every 30 seconds the agent on a watching node asks ClusterForge `GET /api/v1/health/monitoring`. That answers 200 when the server, its database and the monitoring work. It says 503 when the database does not answer or no monitoring round ran for five minutes.
- Without a good answer for the set time (5 minutes by default) the node posts the alarm straight to your notification channels, with the reason: not reachable, an error, or the monitoring stands still. It repeats the alarm every hour by default while the outage lasts.
- After two good answers in a row it sends *ClusterForge works again*.
- When a channel does not accept the message, the node tries again at the next check.

The nodes have ready-made messages, so they need nothing of ClusterForge during the outage. The server updates them within a minute when a channel or setting changes.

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

The item `cf.watch.paths` counts the ways an alarm about ClusterForge itself can go out: watching nodes that answered lately plus the ntfy channels with the dead man's switch. The template *ClusterForge zelf (HA)* raises a problem when there are none.

## API

| Method | Path | |
| --- | --- | --- |
| `GET`, `PUT` | `/api/v1/monitor/watch` | read or change the nodes, channels and times |
| `POST` | `/api/v1/monitor/watch/{nodeId}/test` | test from a node |
| `GET` | `/api/v1/health/monitoring` | what the nodes read; needs no session |

The first two are for administrators.
