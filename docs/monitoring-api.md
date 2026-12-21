# Compatible monitoring API

The monitoring plugin answers a JSON-RPC 2.0 API with the method names, parameters and field names of the Zabbix API. Dashboards, scripts and integrations that read from Zabbix today (for example the Grafana data source, or scripts built on a Zabbix API client library) keep working when you point them at ClusterForge. The plugin **Monitoring** must be on.

It is a compatible subset, not a full implementation: it reads, and it can acknowledge and close problems. Configuration is done in ClusterForge itself. Unknown methods answer `Method not found.` (`-32601`), and parameters it does not know are ignored.

## Address and token

- `POST /api/v1/monitor/jsonrpc`, also reachable as `POST /api_jsonrpc.php` for clients that add that path to the base address themselves.
- Create a token under **Settings → API tokens** with the purpose **Compatible monitoring API (read)**, scope `monitor.api`, or **(read and acknowledge problems)**, scopes `monitor.api` and `monitor.ack`.
- Send the token as `Authorization: Bearer <token>`. Older clients that put it in the `auth` member of the request also work. `user.login` with a user name and password is not supported.
- `apiinfo.version` answers without a token and reports `7.0.0`.
- A batch (a JSON array of calls) holds up to 50 calls; a request is at most 1 MB.

## Methods

| Method | Supported parameters |
| --- | --- |
| `apiinfo.version` | none |
| `hostgroup.get` | `groupids`, `hostids`, `selectHosts` |
| `host.get` | `hostids`, `groupids`, `templateids`, `monitored`, `selectGroups`/`selectHostGroups`, `selectTags`, `selectInterfaces`, `selectInventory`, `selectParentTemplates` |
| `template.get` | `templateids`, `hostids`, `selectTags` |
| `item.get` | `hostids`, `itemids`, `selectHosts` |
| `history.get` | `itemids` (required), `hostids`, `time_from`, `time_till`, `sortorder`, `limit` |
| `trigger.get` | `hostids`, `triggerids`, `only_true`, `min_severity`, `selectHosts` |
| `problem.get` | `eventids`, `hostids`, `objectids`, `severities`, `acknowledged`, `recent`, `time_from`, `time_till`, `selectTags`, `selectAcknowledges` |
| `event.get` | as `problem.get`, plus `selectHosts`; includes problems resolved in the last 7 days |
| `maintenance.get` | `maintenanceids`, `selectHosts` |
| `event.acknowledge` | `eventids`, `action` 1 (close), 2 (acknowledge) and 4 (message), combined; needs `monitor.ack` |

Every `get` method also takes `output` (`extend` or a list of fields), `filter` (exact match), `search` (case-insensitive substring), `sortfield`, `sortorder`, `limit` and `countOutput`.

## How ClusterForge maps onto the model

- Ids are ClusterForge UUIDs as strings.
- Host groups are the clusters; hosts outside a cluster are in **Hosts without cluster**.
- Items and triggers belong to templates in ClusterForge but to hosts in this API, so their ids are derived from the host and stay the same between calls.
- Item `type` and `value_type` use the numbers of the original API (for example `2` trapper, `20` SNMP agent; `0` float, `3` unsigned).
- `history.get` reads numeric values from the metrics store at most once a minute; longer ranges are thinned to 10,000 points per item. Text items return only their last value.
- Cluster-wide problems have no host and are left out when you filter on `hostids`.
