# One list of problems

ClusterForge reports trouble in two ways. A trigger of the monitoring that fires is a problem under *Monitoring → Problems*. ClusterForge itself also raises alerts that no trigger is behind: a cluster that is down or has split-brain, a systemd service that failed for an hour, a disk fault, a VIP that does not answer from outside. Those follow the rules under *Settings → Notifications* and were never in that list.

The plugin *One list of problems* shows the second kind in the list of the first, on the host or the cluster it is about. It is experimental and off until you turn it on under *Settings → Plugins*. It needs the monitoring plugin.

## What it adds

| With the plugin on | |
| --- | --- |
| One place to look | Every problem is under *Monitoring → Problems*, marked *ClusterForge itself* when it comes from an alert of ClusterForge and not from a trigger |
| The availability of a service | A service counts the problems that carry its tags, so a cluster that was down for an hour is an hour of downtime in its SLA |
| Reminders and escalation | The later steps of the alert actions apply: an escalation after some minutes, a reminder until someone acknowledges the problem |
| Acknowledge and close | With a comment, like any other problem |
| Planned maintenance | A maintenance window of the monitoring covers these problems too |

Nothing changes in how ClusterForge sends its own alerts. The first alert and the message that it is over still come from ClusterForge itself, with the rules, the mutes and the channels under *Settings → Notifications*. Nothing is sent twice and nothing is left out.

## What appears in the list

| Kind | Examples | When it ends |
| --- | --- | --- |
| What is down now | A cluster that does not work or has split-brain, a guest that should run and is off, a mount that does not answer | When ClusterForge no longer lists it as down |
| An alert with an end | An incident, a systemd service that failed for an hour, a replica that does not replicate, a database that does not start, a VIP that does not answer from outside, lost files in SeaweedFS, a firewall that could not be repaired | When ClusterForge reports that it is over |
| An alert that ends without a message | PostgreSQL that has almost no connections left, a database that is stuck, a service in a crash loop, ZFS that keeps pruning its cache, a standby that is not ready, a CrowdSec source of which no line is recognised | When ClusterForge records in the logbook that it is over. It has no alert for that; the list follows the logbook |
| An alarm without an end | A SMART fault, a worn disk, a VIP that keeps changing owner, a PostgreSQL process that was left behind, a configuration backup that failed, a security tool that hit its time limit | When you close it, or by itself after the days under *Monitoring → Noise* |

The problems of the monitoring itself and of Zabbix are not copied: they have their lists already.

The name of the problem is the title of the alert and the last value is its text. The same alert again changes the text and, when it got worse, the severity; it never opens a second problem.

### Where it stands

| The alert is about | The problem stands on |
| --- | --- |
| A node the monitoring knows | The host of that node, with its tags |
| A cluster, or a node the monitoring does not know | The cluster |
| Neither | *ClusterForge* |

The tags of the host or the cluster (`role`, `cluster`, `env` and your own) are what a service and an alert action match on.

### Severity

The severity is the priority of the alert in the fixed table of the central notifications.

| Priority | Severity |
| --- | --- |
| 5 | Disaster |
| 4 | High |
| 3 | Average |
| 2 | Warning |
| 1 | Information |

## Who sends which message

| Message | Sent by | To |
| --- | --- | --- |
| The first alert | ClusterForge itself, as before | The channels of *Settings → Notifications* |
| A later step or a reminder | The alert actions of the monitoring that match the problem | The channels of the step |
| Acknowledged, or closed by hand | The monitoring, when the action says so | The channels that got a step or a reminder |
| It is over | ClusterForge itself. Only when it sends no such message (its rule is off, or it has no alert for the end) the monitoring says it | From the monitoring: the channels that got a step or a reminder |

An action whose first step has no delay counts that step as taken: ClusterForge sent the alert. Its repetition and the steps after it go out as for any problem. A first step with a delay goes out when the delay is over and the problem is still open and not acknowledged.

With no alert action defined, no reminders go out: only ClusterForge's own alert.

### A problem that gave no alert

An alert that ClusterForge did not send still gives a problem: its rule is off under *Settings → Notifications*, or an administrator muted it. The list shows why, and no reminders go out for it. When the mute ends while it is still down, or a later alert about the same problem does go out, the reminders start from then.

The *Mute* button of the monitoring is not offered for these problems. Mute the alert where it comes from, under *Settings → Notifications*; the list follows.

### With the central notifications

With the plugin *Central notifications* on, every message about a problem carries one problem number. A reminder, an acknowledgement and the end that the monitoring sends go out under the number of the first alert of ClusterForge, so a phone shows one thread per problem.

The central notifications keep their own list. An alarm without an end expires there six hours after the last message about it, and closing a problem on that page does not close it under *Monitoring → Problems*. Closing a problem by hand under *Monitoring → Problems* closes it there when the monitoring sends that message, so when a step or a reminder went out.

## Maintenance and the SLA

A maintenance window of the monitoring that covers the host or the cluster, or a node that is in maintenance or being drained, marks the problem as planned. It stays in the list, no reminders go out, and the time does not count as downtime. When the maintenance is over and the problem is still there, it counts again and the reminders go on.

A service counts a problem of ClusterForge itself when it carries the tags of the service at or above its lowest severity. An alarm without an end never counts as downtime: it says that something happened, not for how long.

## Closing

Every problem of ClusterForge itself can be closed by hand, with *Acknowledge* and the box *Close the problem*. This is on purpose: the list mirrors what ClusterForge reports, and an end that never arrives must not keep a problem open for good.

| Closed by hand | It comes back |
| --- | --- |
| A problem that is down now | After it worked again and went down once more |
| Any other problem | With the next alert of ClusterForge about it, as a new problem |

A problem without news for the number of days under *Monitoring → Noise* (*Close by itself after*, 14 by default, 0 is off) closes by itself, like the problems of the monitoring. That covers an alarm nobody closed and a problem whose end was missed.

## Turning the plugin on and off

Turning it on starts from that moment. Earlier alerts are not replayed; what is down right now appears at once.

Turning it off closes the open problems of ClusterForge itself in the list, without a message. The alerts of ClusterForge are not touched.

## API

`GET /api/v1/monitor/problems` gives these problems with the others. The field `source` is `core` for a problem of ClusterForge itself and empty for a problem of a trigger. Such a problem has no `trigger_id`, and `manual_close` is true. Acknowledging and closing go through `POST /api/v1/monitor/problems/{id}/ack` as for any problem.

The events `monitor.problem_opened`, `monitor.problem_escalated`, `monitor.problem_acked` and `monitor.problem_resolved` of such a problem carry `alert_key`: the key of the alert of ClusterForge behind it, which a webhook receives as `key`.
