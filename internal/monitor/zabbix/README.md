# Official Zabbix templates

These files are unmodified copies of official templates from the Zabbix
source tree, branch `release/7.0`, directory `templates/`:

| File | Upstream path |
| --- | --- |
| `linux_by_zabbix_agent.yaml` | `templates/os/linux/template_os_linux.yaml` |
| `proxmox_ve_by_http.yaml` | `templates/app/proxmox/template_app_proxmox.yaml` |
| `network_generic_device_by_snmp.yaml` | `templates/net/generic_snmp/template_net_generic_snmp.yaml` |
| `opnsense_by_snmp.yaml` | `templates/app/opnsense_snmp/template_app_opnsense_snmp.yaml` |

Copyright (C) Zabbix SIA. Zabbix 7.0 and its templates are licensed under the
GNU Affero General Public License v3.0, the same license as ClusterForge.

ClusterForge ships them as import packs (*Monitoring → Templates → Import →
Base templates*) so a host can start from the same template as in
Zabbix. ClusterForge answers their items itself: agent keys through the
ClusterForge agent, the Proxmox API items through its own Proxmox connection,
and SNMP through the monitoring proxy. Graph prototypes are not imported,
because ClusterForge draws every item.

On import, ClusterForge renames "Zabbix agent" to "agent" and "Zabbix
server/proxy" to "monitoring server/proxy" in names, expressions and
dependencies (for example *Linux by agent*). The files here stay unmodified.

To update, copy the files again from the new Zabbix release branch and run
`go test ./internal/monitor -run TestOfficialZabbixTemplates`, which fails when
an item, trigger or discovery rule of these templates can no longer be read.

These packs are optional. Since version 3.0 of the shipped templates the
default templates are written for ClusterForge (*ClusterForge Linux-basis*,
*ClusterForge ICMP-ping*, *ClusterForge SNMP-apparaat*), and nothing here is
imported automatically any more. A copy imported by an earlier version stays
as it is, but *ClusterForge Linux-node* no longer links it.
