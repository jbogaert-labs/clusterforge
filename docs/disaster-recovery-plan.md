# Disaster recovery plan

A disaster recovery plan (DRP) answers three questions before anything goes wrong: what do I lose, how long does recovery take, and what do I do in which order. ClusterForge already knows much of what such a plan needs: which app depends on which, where every node runs, how old the backups are and how long a restore took in the sandbox.

The plugin *Disaster recovery plan (DRP)* puts a plan on top of that. It is experimental and off until you turn it on under *Settings → Plugins*.

The plan starts with the apps: how important each one is, how long it may be down and how much data it may lose. Everything else in a plan is measured against those three values, so they come first.

## Apps

An app is a cluster, or a node without a cluster. A node that belongs to a cluster is part of the app of that cluster. A Proxmox host is not an app: how much its failure matters follows from what runs on it.

The firewall (OPNsense), the backup server (Proxmox Backup Server), a storage server (TrueNAS) and ClusterForge itself are apps like any other. The plan knows what they are, and proposes their importance from that. ClusterForge recognises itself by the template of its cluster, or by the guest this server runs on.

A node that is decommissioned is left out.

### VMs and containers that are not in the plan

A VM or container in Proxmox is in the plan when the node that runs on it is part of an app. Some are not: a VM without an agent, a VM whose node is not linked to it yet, or one whose node was decommissioned. The plan cannot say how important those are and names them in no recovery, so the page lists them apart under *not in the plan*, with the host they are on and whether they run. Install the agent on such a VM, or link it to its node under *Proxmox*, and it gets an importance and targets like every other app.

Templates and the sandboxes of the backup check are left out: there is nothing to plan for.

## Importance, RTO and RPO

Every app has one of three levels of importance. Each level comes with a proposal for two targets:

- **RTO**, the recovery time: how long the app may be down.
- **RPO**, the data loss: how much data the app may lose, as the time between the last usable backup and the moment things went wrong.

| Importance | What it means | Proposed RTO | Proposed RPO |
| --- | --- | --- | --- |
| Critical | Without it other apps do not work, or recovery itself gets hard. It comes back first | 1 hour | 26 hours |
| Important | You notice at once when it is down. It follows as soon as what is critical works again | 4 hours | 26 hours |
| Can wait | It can wait until the rest works again | 3 days | 8 days |

The numbers follow what ClusterForge already used: 1 hour and 26 hours are the targets of a prod cluster without targets of its own (a nightly backup with some room), and 8 days is the oldest backup the backup check accepts when nobody chose otherwise. They are a starting point. You change them per app.

A target of 0 means that there is no target.

## What ClusterForge proposes

ClusterForge proposes an importance for every app and says why, in this order:

| App | Proposal |
| --- | --- |
| ClusterForge itself | Critical: without it there is no monitoring, no alert and no help with the recovery |
| The firewall | Critical: everything behind it depends on it |
| The backup server | Critical: without it nothing can be restored |
| An app that a prod app does not work without | Critical, with the names of those prod apps |
| A storage server | Important; choose the importance by what is stored on it |
| Another prod cluster | Important |
| A cluster in test or lab | Can wait until prod works again |
| Another node without a cluster | Can wait: ClusterForge does not know its environment |

Which app does not work without which comes from the dependencies (*Infrastructure → Map → Dependencies*). Only a dependency that someone confirmed and that is hard counts: without a soft dependency an app keeps working, and a suggestion nobody looked at is no ground for a plan. An app is also needed by a prod app through another app: when the shop needs the login service and the login service needs the database, the database is critical as well.

If a proposal looks wrong, check the dependencies first. A missing or unconfirmed dependency is the usual reason.

## Confirming and changing

Go to *Maintenance → Disaster recovery plan*. The page shows the apps per level of importance, with for each app its targets, why ClusterForge proposes what it proposes, which apps it needs and which apps need it.

A value nobody confirmed yet is marked as a *proposal*. As an administrator you can:

- **Confirm** an app: its proposal is kept as it shows.
- **Change** an app: choose another importance, or type other targets in minutes, hours or days. A target that still was the proposal of the old level follows to the proposal of the new level; a target you typed yourself stays.
- **Back to proposal**: forget what was chosen for the app.
- **Accept all proposals**: confirm every app that still shows a proposal in one go. What you chose yourself stays as it is.

Until you choose, the plan works with the proposal. Once a value is confirmed it stays, also when the dependencies change later. The page then shows next to it what ClusterForge would propose now.

Every signed-in user can read the plan. Only an administrator changes it.

## The targets of a cluster and its DR rehearsal

The RTO and RPO of a cluster are the same two numbers as the targets of its DR rehearsal (the page of the cluster, under *Disaster drills*). Change them in either place and the other shows the same, so the plan and the rehearsal never compare with different targets.

Two things follow from that:

- As long as the targets of a cluster are a proposal, its DR rehearsal keeps comparing with the default of its environment: 1 hour and 26 hours for prod, no target for test and lab. Confirming the proposal makes it the target of the rehearsal too.
- *Back to proposal* makes the cluster follow the default of its environment again.

The targets of a node without a cluster are kept by the plan itself.

## What the plan does not do

The plan only reads. It starts no restore, changes no backup and no backup job, and touches no node. The only things it writes are its own choices and, for a cluster, the two targets.

## Turning the plugin off

The page and the API go away. What you chose stays stored and is there again when you turn the plugin back on. The targets of a cluster keep counting for its DR rehearsal.

## API

Under `/api/v1`, with the plugin on:

| Call | What it does |
| --- | --- |
| `GET /drp/apps` | The apps with the importance and the targets that count now, which of them were chosen, what ClusterForge proposes and why, and which apps they need. Also the three levels with their proposed targets, and the VMs and containers that are not in the plan. For every signed-in user |
| `PUT /drp/apps/{kind}/{id}` | Chooses the importance and the targets of an app (administrators): `tier` (`critical`, `important` or `deferrable`), `rto_minutes` (0 to 10080) and `rpo_hours` (0 to 8760). `kind` is `cluster` or `node` |
| `DELETE /drp/apps/{kind}/{id}` | Forgets what was chosen for an app (administrators) |
| `POST /drp/apps/accept` | Confirms every proposal that is still open (administrators). Answers 503 when the dependencies could not be read at that moment, because the proposals would then differ from what the page showed |

## In the event log

The event log gets a line when the importance or the targets of an app change, when an app goes back to its proposal and when the proposals are accepted, with who did it.
