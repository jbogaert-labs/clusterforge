# The last change in the notification

A notification about a problem names what changed shortly before the problem on that node or in that cluster, and the address of the runbook of the cluster. Most problems follow a change, so the first thing to check arrives together with the alert.

The plugin *Last change in the notification* is experimental and off until you turn it on under *Settings → Plugins*. It needs no other plugin.

## What you get

```text
web-01: nginx does not answer
Problem (high) on web-01. Last value: 0.

Changed shortly before the problem:
14:02 web-01: nginx updated from 1.24.0 to 1.26.0 (and 11 other packages)
13:51 Apply: Web
13:44 web-02: /etc/nginx/nginx.conf changed
Runbook: https://cf.example.com/documentatie?cluster=web&hoofdstuk=draaiboek
```

When ClusterForge saw nothing change, the notification says so in one line: *No change seen in the half hour before the problem.* That is information too: the cause is then more likely outside what ClusterForge can see, such as hardware, the network or another system.

The lines are in the language of the server, and the times in its time zone.

## Where the changes come from

| Source | What is in it |
| --- | --- |
| The event log | What ClusterForge did, or what someone did through it: a task such as an apply, an update or a repair, a node that went into maintenance, a changed specification, a change from Git |
| The journal of the agent | What happened on the node, also outside ClusterForge: packages installed, updated or removed, configuration files that changed, services started, stopped or restarted, a reboot, a login over SSH, and on a Proxmox host the actions on its guests |

The agent sends its journal every 30 seconds. It never holds the content of a file or a command line, and a login over SSH is named without its address.

The same analysis that writes *What went wrong* for an incident ranks the changes. It weighs three things:

- **How long before.** A change just before the problem counts fully; the weight halves every ten minutes.
- **How near.** The node itself counts most, then the other nodes of its cluster, then a cluster it depends on and the other guests on the same Proxmox host.
- **What kind.** A task, a package update, a stopped guest or a changed configuration file weighs more than a login.

The notification names at most three changes, the most likely cause first. That is why the lines are not always in order of time. A change that is too far from the problem to be a cause is left out. Packages of one update on a node are one line with a count, and so are files that changed together and the steps of one task.

Only what happened in the half hour before the problem began counts. What happened after that is an answer to the problem, not a cause, and is not named.

For most notifications the problem begins with the notification. Where ClusterForge knows that the problem is older than its notification, the half hour is counted back from the start of the problem:

| Notification | The half hour is counted back from |
| --- | --- |
| A service that has failed for more than an hour | The moment ClusterForge saw it fail |
| A guest that is off although it starts at boot, a mount that no longer answers | The moment it stopped or hung |
| A problem of the monitoring | The moment the problem opened. That is earlier than the notification for a next step of an alert action, and for a problem that was held back first, during maintenance or below an outage |
| An incident | Its first symptom, as on the page of the incident |

## Which notifications get the lines

| Notification | Lines |
| --- | --- |
| The first notification of a problem: a problem of the monitoring, a service that is down, an alarm of ClusterForge itself such as a unit that keeps failing or a replica that stopped replicating, an incident, a problem from Zabbix | The changes and the runbook |
| A next step of an alert action, an incident that got worse | The changes and the runbook. It can be the first that someone hears of the problem: the step goes to another channel, or the incident was not serious enough for a notification before |
| A reminder of an alert action | The runbook only. The notification it repeats named the changes |
| Resolved, acknowledged | None |
| A failed task, a login from a new address, an overview, a report, a test message | None: these are about no problem on a node or a cluster |
| Several notifications bundled into one | None: a bundle lists the titles only |

ClusterForge has to know which node or cluster the notification is about. A problem on a device without an agent that is in no cluster gets no lines.

## The runbook

The last line is the address of the chapter *Runbook* in the documentation of the cluster: one sheet for when something goes wrong, with what the cluster is, how to restart it, how failover works, where the backup is and what to do for the best-known alarms.

- It uses the *Address of ClusterForge* under *Settings → Notifications*. Without an address there is no line with the runbook.
- A node that is in no cluster has no runbook.
- An incident about more than one cluster names none, because there is no single runbook to open.

!!! warning "The lines leave ClusterForge with the notification"
    They go to the channels you set up, with the names of nodes, packages, files, services and tasks. For a channel on a service of someone else, such as a public ntfy server or a chat service, decide whether that is acceptable before you turn the plugin on.

## Limits

- At most 30 notifications a minute get their changes looked up. In a storm of alerts the rest goes out with the runbook only.
- Looking up may take three seconds. After that the notification goes out as it is, and so do the notifications of the next minute: a slow database never holds up the alerts.
- A notification that a channel refused is sent again later with the lines it had the first time.
- A node with an agent that is too old for the journal only shows what ClusterForge did itself.
