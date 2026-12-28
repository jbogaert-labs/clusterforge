# Monitoring templates

ClusterForge ships monitoring templates for what it deploys and manages. A template only measures something once it applies to a host.

## What a template applies to

On a template, **Link** applies it to one of these:

| Link to | Applies to |
| --- | --- |
| Every node of a kind | every node of that kind, also one that joins later |
| Every node of a cluster | the nodes of one cluster |
| Every node with a role | the nodes with that role in their cluster, such as `galera` |
| One host | that host only |

A host gets every template that applies to it in any of these ways.

The templates of applications and databases belong to a cluster. With the plugin [Monitoring in the cluster template](monitoring-cluster-template.md) on, ClusterForge links them by itself to the clusters it rolls out and to the clusters it put a database on.

## Kinds of node

ClusterForge reads the kind of a node from what its agent reports.

| Kind | Shipped template |
| --- | --- |
| LXC container | *ClusterForge LXC-container* |
| Virtual machine | *ClusterForge VM* |
| Linux on its own hardware | *ClusterForge Linux-node* |
| Proxmox host | *ClusterForge Proxmox VE* |
| Proxmox Backup Server | *ClusterForge PBS* |
| OPNsense firewall | *ClusterForge OPNsense* |
| TrueNAS server | none |

A node can have more than one kind: a Proxmox Backup Server in a container is both. A node whose agent has not reported yet has no kind, and neither has a device without an agent.

A new installation links these templates to their kind by itself, so every node is monitored from the start. An installation that already had the templates keeps its own links. There, **Link default templates** on *Monitoring → Hosts* adds the missing links in one step. Remove a link on the template when you want to choose yourself.

One shipped template waits for you: *ClusterForge Docker-containers* follows every container of a node one by one, and is linked to nothing until you link it. See [Container monitoring](monitoring-containers.md).

## Hosts without a template

ClusterForge checks nothing on a host that no template applies to.

- *Monitoring → Hosts* names these hosts at the top of the page.
- The template *ClusterForge zelfbewaking* raises the warning *Hosts without a template* after half an hour. The item next to it gives the names. In a cluster of ClusterForge nodes only the node with the main VIP reports it, so the problem shows once.

## Items without a value

A check that fails gives no value, and a rule on an item without a value says nothing: it does not alert, and nothing shows that it cannot. The template *ClusterForge zelfbewaking* counts those items over all hosts and raises the warning *Items without a value* when there are more than `{$CF.MON.ITEMS.FAILING.MAX}` (default 0) for a quarter of an hour. The problem names per host how many there are, with the first item and its error: `web1: 3 (cf.http.local[8088,/health]: no answer on port 8088)`. *Latest values* of the host shows each of them.

An item counts when its checks still run and fail, and its last value is at least half an hour and two of its intervals old. Not counted:

- an item that does not apply to the host, and an item that only lacks a value because the item it is made from has none;
- a host in maintenance, and a node whose agent does not answer: the rule *Agent does not report* speaks for that node, and every item of it would count;
- an item nothing checks any more, such as one of a host whose proxy is away.

The usual causes are an agent that is too old for the item, a service or a path that does not exist on that host, missing permissions, or a device that does not answer. Fix the cause or turn the item off on that host; raise the macro when a known number may stay that way.

| Item | Value |
| --- | --- |
| `cf.mon.items.failing` | Number of items without a value over all hosts |
| `cf.mon.items.failing.list` | The hosts, the one with the most first, at most twenty |

In a cluster of ClusterForge nodes only the node with the main VIP reports, so the problem shows once.

## Limits and changes on a node

The template *ClusterForge Linux-basis*, which every template for a Linux node builds on, watches the limits of the kernel and the traffic on the network cards:

| Rule | Severity | When |
| --- | --- | --- |
| *Bijna aan de grens voor processen* (close to the limit for processes) | Warning | The node runs more than `{$KERNEL.PROC.PUSED.MAX}` (80) percent of the processes the kernel allows (`kernel.pid_max`). At the limit nothing starts any more: no service, no job and no login |
| *Grens voor processen is laag* (the limit for processes is low) | Information | The kernel allows fewer than `{$KERNEL.MAXPROC.MIN}` (1024) processes |
| *Grens voor open bestanden is laag* (the limit for open files is low) | Information | The kernel allows fewer than `{$KERNEL.MAXFILES.MIN}` (256) open files on the whole system (`fs.file-max`) |
| *...: link bijna vol* (link nearly full) | Warning | The traffic on a network card has been above `{$IF.UTIL.MAX}` (90) percent of the speed of its link for a quarter of an hour, in either direction. The problem closes 3 points under the mark |

Set the mark of one card with a macro context, such as `{$IF.UTIL.MAX:"eno1"}`. The rule only exists for a card with a speed of its own: a bridge, a VLAN and the interface of a container have none, and a bond has that of its cards.

Other rules do not say that something is wrong, only that something is no longer what it was at the measurement before:

| Rule | Template | What changed |
| --- | --- | --- |
| *Hostnaam gewijzigd* (host name changed) | *ClusterForge Linux-basis* | The name the machine gives itself. The name of the node in ClusterForge does not change with it |
| *Besturingssysteem gewijzigd* (operating system changed) | *ClusterForge Linux-basis* | The name or the version of the operating system |
| *Aantal geïnstalleerde pakketten gewijzigd* (number of installed packages changed) | *ClusterForge Linux-basis* | Software was added or removed. A package that only got a newer version does not count |
| */etc/passwd gewijzigd* (/etc/passwd changed) | *ClusterForge Linux-basis* | A user was added, removed or changed |
| *Versie van Docker gewijzigd* (version of Docker changed) | *ClusterForge Linux-node* | Docker was updated or put back |
| *Versie van ClusterForge gewijzigd* (version of ClusterForge changed) | *ClusterForge zelfbewaking* | The version of the server itself. In a cluster of ClusterForge nodes the problem shows on the node with the main VIP |
| *...: andere versie actief* (another version active) | the templates of the applications | Another version of the application was built on the node, or runs there |

These rules have the severity *Information*. A problem closes by itself after half a day, or sooner by hand. A new operating system also brings other packages and users, so those two rules keep silent behind *Besturingssysteem gewijzigd*, and all three behind *Hostnaam gewijzigd*.

The items behind these rules keep a value when it differs from the one before, the same value once every twelve hours, and the first value after a check that failed. An empty answer is never kept, so a service that says nothing for a moment is not a change. To follow something else this way, give its item the preprocessing steps *matches regular expression* `\S` with the error handler *discard value* and *discard unchanged with heartbeat* `12h`, and make a rule with `change(/host/key)<>0`.

| Item | Value |
| --- | --- |
| `agent.hostname`, asked from the agent | The host name the machine gives itself. The built-in items `agent.hostname` and `system.hostname` give the name of the node in ClusterForge, which does not change with the machine |
| `system.sw.os` | The name and the version of the operating system |
| `cf.packages.installed` | The number of installed packages (dpkg), from the agent. *Does not apply* on a node without dpkg |
| `cf.docker.version`, `cf.aiverslag.version` | The version of Docker and of AI-verslag on the node. *Does not apply* where it is not installed |
| `cf.mon.version` | The version of ClusterForge itself: that of the server that runs the monitoring, the same on every host |
| `cf.mon.reporter` | 1 on the host that reports for ClusterForge itself: the node with the main VIP in a cluster of ClusterForge nodes, every host outside one. Add `and last(/host/cf.mon.reporter)=1` to a rule on something every node sees alike, and its problem shows once |

`cf.packages.installed` asks for an agent of this version. On an older agent the item shows *does not apply* and asks for the update, and its rule keeps silent.

## Importing a template

On *Monitoring*, **Import template** reads a Zabbix export (YAML or JSON), a pack that ships with ClusterForge or a Nagios configuration. **Check** shows per template what comes over; nothing is saved until **Import**.

The report of a template has two lists, and each line gives its reason:

- **Parts left out** is what ClusterForge cannot read. An item is left out when one of its preprocessing steps is a kind ClusterForge does not have, holds a JSONPath or a regular expression it cannot read, or runs JavaScript that uses something its JavaScript lacks, such as `HttpRequest`. Every item made from that item and every trigger that needs it goes with it. A prototype that cannot be read is left out on its own: its discovery rule keeps the others.
- **Parts imported but not measured** is what stays in the template without a value: a key the ClusterForge agent does not know (it only gets a value on a node that has a `UserParameter` for it), a script item, a log item, an HTTP item that signs in, and every item made from one of these. A trigger on such an item never alerts.

Trigger prototypes that an export lists under an item prototype come over together with their dependencies. Two triggers with the same name in one template get their severity behind the name, such as `Disk space is low (Warning)`.

## API

| Call | Does |
| --- | --- |
| `POST /api/v1/monitor/templates/{id}/links` with `{"node_kind": "lxc"}` | links a template to a kind: `lxc`, `vm`, `physical`, `proxmox`, `pbs`, `opnsense` or `truenas` |
| `POST /api/v1/monitor/default-links` | links the shipped templates to their kind where that link is missing; returns the links it made |
| `GET /api/v1/monitor/hosts` | every host with the templates that apply to it |
