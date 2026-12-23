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

## Hosts without a template

ClusterForge checks nothing on a host that no template applies to.

- *Monitoring → Hosts* names these hosts at the top of the page.
- The template *ClusterForge zelfbewaking* raises the warning *Hosts without a template* after half an hour. The item next to it gives the names. In a cluster of ClusterForge nodes only the node with the main VIP reports it, so the problem shows once.

## API

| Call | Does |
| --- | --- |
| `POST /api/v1/monitor/templates/{id}/links` with `{"node_kind": "lxc"}` | links a template to a kind: `lxc`, `vm`, `physical`, `proxmox`, `pbs`, `opnsense` or `truenas` |
| `POST /api/v1/monitor/default-links` | links the shipped templates to their kind where that link is missing; returns the links it made |
| `GET /api/v1/monitor/hosts` | every host with the templates that apply to it |
