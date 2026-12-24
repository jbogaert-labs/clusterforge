# Cause above consequence

When one thing fails that others stand on, the list fills up. A Proxmox host goes away: every guest on it stops answering, every cluster with a member there loses a node, and every check through one of them fails. That is one outage, and a screen full of problems that each alert on their own.

The plugin *Cause above consequence* turns that into one problem for the outage, with what follows from it below that problem. It is experimental and off until you turn it on under *Settings → Plugins*. It needs the monitoring plugin.

## What counts as an outage

| Outage | ClusterForge calls it one when | What follows from it |
| --- | --- | --- |
| A Proxmox host | The agent of the host is gone and no guest on it answers either | Every problem of the host and its guests, and of the clusters that lose a node to it |
| The firewall | Every firewall that holds a gateway address is gone, and so is every node that has that address as its gateway | Every problem of those firewalls and of the nodes behind those addresses, and of the clusters with such a node |
| A service that others depend on | The dependency graph says that a cluster or node is down because a service somewhere else is down | The problems of the apps of that cluster or node. What its machines say (a disk, the load, updates) does not follow: that has nothing to do with the service |

A node is gone when ClusterForge has not heard its agent for 90 seconds, the same moment the node page calls it offline.

A guest that still answers proves that its host runs: then only the agent of the host is down, and that is a problem like any other. In the same way a node that still answers through a gateway address proves that the firewall routes. With two firewalls (CARP) both have to be gone.

For a service only a hard dependency counts, one that takes down what depends on it. A dependency that only makes an app worse is no outage.

Where two outages overlap there is one cause. A firewall that runs as a guest on the host that is out belongs to that host, with everything behind it. A host behind the firewalls that are out belongs to the firewall, with its guests. A service whose every node is unreachable through such an outage follows from that outage too.

### What ClusterForge reads it from

Nothing has to be configured: the plugin uses what ClusterForge already knows.

| Fact | Source |
| --- | --- |
| Which guest runs on which host | The Proxmox connection, the same link that shows the host on the page of a node |
| Which node is a Proxmox host | The facts of the agent on the host |
| Which firewall holds which address | The facts of the agent on an OPNsense firewall: its own addresses and the virtual ones |
| The gateway of a node | The facts of its agent |
| Which service depends on which | The confirmed services and arrows under *Dependencies* |

## What you see

The outage has a problem of its own under *Monitoring → Problems*, marked *Cause*.

| Outage | Name of the problem | It stands on |
| --- | --- | --- |
| A Proxmox host | *Proxmox host unreachable: its guests go down with it* | The host |
| The firewall | *Firewall unreachable: everything behind it goes down with it* | The first firewall by name |
| A service | *postgresql is down: what depends on it goes down with it*, with the name of the service | The cluster or the node the service runs on |

Its last value says how much follows from it and names the worst five: `12 problems on 4 hosts follow from this: web-1: Agent unreachable; …`.

Below it, folded, hang the consequences. A consequence that the outage held back says so: *No alert: consequence of: outage of pve-1*.

The problem of the outage is as severe as the worst problem below it that would have alerted on its own. It never becomes lighter while it is open. You can acknowledge it, with a comment, like any problem. You cannot close it by hand: ClusterForge sees for itself when the outage is over, and would open it again at once. It ends when the outage is over, or when nothing follows from it any more.

In the availability of a service the problem of the outage does not count. The consequences do, each on its own host, as they would without the plugin.

## Which problems follow

| A problem | What happens |
| --- | --- |
| Opens while the outage is on | It hangs below the outage and does not alert |
| Alerted in the time between the start of the outage and the moment ClusterForge saw it, about a minute and a half | It keeps its alert and hangs below the outage. Its reminders wait. The same holds for problems that went out as one group alert |
| Was open before the outage began | It stays on its own: it has another cause |
| Was held back by its own maintenance or job, which ends during the outage | It waits below the outage instead of alerting about a machine that cannot answer |
| Is an alert of ClusterForge itself about a node that the outage takes down (plugin [One list of problems](monitoring-one-list.md)) | ClusterForge sends its alert as always. The problem hangs below the outage and its reminders wait |

An outage begins when the last of what it takes down was heard. An agent that stopped a day before its host went down does not make a day of problems follow from the outage.

## Alerts

The outage alerts through the alert actions under *Monitoring → Alert actions*, like a problem of a trigger: the channels of the actions that match its host, its tags and its severity, then the later steps and the reminders until someone acknowledges it.

| Moment | Message |
| --- | --- |
| ClusterForge sees the outage, and something follows that would alert | One alert for the outage |
| Something worse follows later | The outage alerts again, with the higher severity. A group never hides a disaster |
| The outage is over | *Resolved*, to the channels that heard of it |
| Five minutes later | What is still open alerts on its own, and its reminders go on |
| A consequence that never alerted recovers | No message |
| A consequence that had alerted before recovers | Its own *Resolved* |

The outage never alerts about something that would have stayed quiet without it. A consequence that a mute, its own maintenance or a dependency keeps quiet does not make the outage more severe.

The five minutes are there because a host that is back does not have its guests back yet. A problem that opens in those minutes on a guest that is still starting waits too.

## Planned work

An outage you planned is expected, and so is everything that follows from it. The problem of the outage is listed with the reason and does not alert, and neither does anything below it, while:

- the node of the cause is in maintenance or being drained,
- a maintenance window of the monitoring covers its host or its cluster,
- a job of ClusterForge runs on it, such as a reboot or an update.

When the work is over and it is still out, the outage alerts.

## Limits

- After a start of the server the engine waits two minutes before it believes that a node is gone: the agents still have to report back in. In those minutes what hangs below an outage stays there, and a new problem alerts as without the plugin.
- The five minutes after an outage are kept in memory. When the server restarts in them, what is still open alerts once the two minutes above are over.
- A host is only seen as out through its agent. A Proxmox host without the ClusterForge agent, or one without a guest that ever reported, gives no outage.
- Only OPNsense firewalls with the agent count as firewalls.
- A device that the monitoring watches without an agent (a switch, a camera that is only pinged) is not placed on a host or behind a firewall: its problems stay on their own.
- When two nodes report the same name in Proxmox, ClusterForge cannot tell which host a guest is on, and gives no outage for that name.

## Turning it off

With the plugin off the problems of the outages leave the list without a message: nothing is over, the list only stops grouping. What an outage held back alerts in the next round, as without the plugin.
