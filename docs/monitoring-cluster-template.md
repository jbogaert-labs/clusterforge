# Monitoring in the cluster template

ClusterForge ships a monitoring template for the applications it deploys, and someone had to link it to the cluster after the rollout. A cluster that nobody linked had the checks of its machines and none of its application, and nothing showed that.

A cluster template now names the monitoring template of its application. With the plugin *Monitoring in the cluster template* on, ClusterForge links it by itself to every cluster rolled out from that template, and links *ClusterForge database* to every cluster it put a database on. The plugin is experimental and off until you turn it on under *Settings → Plugins*. It needs the monitoring plugin.

## Which cluster template names what

| Cluster template | Monitoring template it names |
| --- | --- |
| `homepage` (LabBeacon) | *ClusterForge homepage* |
| `vaultx` (Vault-X) | *ClusterForge Vault-X* |
| `cssthema` (LookForge) | *ClusterForge cssthema* |
| `media-platform` (HomeCloud-X) | *ClusterForge media* |
| `clusterforge` (ClusterForge itself) | *ClusterForge zelf (HA)* |

The templates of the applications bring *ClusterForge Linux-node* and *ClusterForge database* along, so they watch the database of their cluster too. What they check is in [Monitoring your applications](monitoring-apps.md) and [Database monitoring](monitoring-databases.md).

The other cluster templates, such as Docker and the generic cluster, name none: there is no shipped template for what you run on them. Their nodes get the checks of the machine from the templates per [kind of node](monitoring-templates.md#kinds-of-node), like every node.

## A database on the cluster

A cluster with a database that ClusterForge put there gets *ClusterForge database*, whichever way the database came: with the cluster template, as with Authentik, Home Assistant and Zabbix, as an option of the rollout, or with *Add database* afterwards. That also holds for a cluster that ClusterForge did not roll out itself. It is linked once the database is there.

A database you installed yourself is not known to ClusterForge. Link the template yourself there, to the node or to its role.

The template is not linked a second time where the template of the application brings it along. When you remove the link of the application, ClusterForge links the database template itself, so the database stays watched. Remove that link too and it stays away.

## When a cluster is linked

- **Clusters that already exist** are linked within a minute after you turn the plugin on.
- **A new cluster** is linked within a minute after its rollout succeeded. While the rollout runs its nodes are still being built, and after a rollout that failed halfway the checks would raise an alarm for an application that was never there. Such a cluster is linked after a rollout that does succeed.

A cluster that ClusterForge did not roll out has no cluster template, so nothing names an application for it: link what you want yourself.

Such a link is an ordinary link of a template to a cluster. It shows on the template under *Monitoring → Templates*, it applies to a node that joins the cluster later, and you remove it there. The event log of the cluster gets the line *Monitoring: template linked*, by the system, with the name of the template.

## Once per cluster

ClusterForge links a template to a cluster once and remembers that it did.

| When you | ClusterForge |
| --- | --- |
| remove a link it made | leaves it away. Link the template again yourself when you want it back |
| had linked the template to the cluster yourself | keeps your link and makes none. When you remove yours later, it stays away |
| turn the plugin off | removes nothing, and stops linking new clusters |
| turn the plugin on again | links the clusters that came in between |

A monitoring template that does not exist, because you removed it, is skipped. When a template with that name is there again, for example after a restart of ClusterForge brought a shipped template back, it is a new template and it is linked.

## The ClusterForge cluster

*ClusterForge zelf (HA)* asks the address of ClusterForge whether the API answers, and reads that address from the macro `{$CF.URL}`. Set the macro on the template once, to the address you open ClusterForge at. Until then the two items that ask that address have no value, raise no problem, and are counted under [Items without a value](monitoring-templates.md#items-without-a-value).
