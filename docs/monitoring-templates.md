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

## API

| Call | Does |
| --- | --- |
| `POST /api/v1/monitor/templates/{id}/links` with `{"node_kind": "lxc"}` | links a template to a kind: `lxc`, `vm`, `physical`, `proxmox`, `pbs`, `opnsense` or `truenas` |
| `POST /api/v1/monitor/default-links` | links the shipped templates to their kind where that link is missing; returns the links it made |
| `GET /api/v1/monitor/hosts` | every host with the templates that apply to it |
