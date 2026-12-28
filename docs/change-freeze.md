# Change freeze

ClusterForge does a lot by itself: it updates clusters in their window, runs the maintenance round, updates agents, tests a failover on its schedule and applies settings where you chose *automatic*. That is what you want in a normal week. It is not what you want while you are away for two weeks: an update that goes wrong on the second day of a holiday either waits until you are back or reaches you there.

With the plugin *Change freeze* on you plan a period in which ClusterForge starts no planned change by itself. Everything that keeps the environment running and safe goes on, and so does everything you start yourself. The plugin is experimental and off until you turn it on under *Settings → Plugins*.

## What waits

During a freeze these wait. Per freeze you choose which of them may still go.

| What waits | After the freeze |
| --- | --- |
| Automatic updates of clusters and nodes | The round starts at once when the update window is still open, otherwise in the next window |
| Security updates in the update window | The same |
| Security updates for actively exploited vulnerabilities (KEV), which otherwise start outside the window | These go on during a freeze unless you tick them too. Held back, they go with the next round in the window |
| Automatic maintenance in the maintenance window | The round starts at once when the window is still open, otherwise in the next window |
| Updating agents automatically | At the next look, within minutes |
| Scheduled failover tests | A test whose moment falls in the freeze is skipped, with the freeze as its reason, and comes again at its next moment |
| Applying the firewall, CrowdSec, the hardening baseline, the Zabbix agent, the Zabbix templates per app and the Docker subnets automatically | At the next look. Their own pages keep showing what would change |
| Keeping OPNsense up to date automatically (aliases, DNS, DHCP) | At the next look |

Nothing is lost: what waited starts by itself after the freeze, in the same way and with the same checks as always.

## What always goes on

- Monitoring, notifications and incidents.
- Back-ups, their checks and the restore drills.
- Self-healing: restarting a stopped service, rebuilding a database replica, freeing a full disk, repairing a CrowdSec bouncer that stopped.
- Blocking attackers: CrowdSec bans are still shared between the nodes.
- Everything you start yourself, with a button or through the API: an update, a maintenance round, *Apply*, a failover test. A freeze holds back what ClusterForge would start, never what you start.
- A task that was already running when the freeze started. It runs to its end.

## Planning a freeze

Go to *Maintenance → Change freeze* as an administrator.

1. Choose *Until*, or one of the quick choices of one to four weeks. Leave *From* empty to start now, or fill it in to plan the freeze ahead, for example for the evening before you leave.
2. Give a reason if you like, such as *Holiday*. It shows in the bar and in the event log.
3. Under *What waits during the freeze* everything is ticked except the updates for actively exploited vulnerabilities. Untick what may still go by itself.
4. Press *Start change freeze* or *Plan change freeze*, and confirm.

A freeze lasts 90 days at most: longer than that without updates is a risk of its own. Several freezes can be planned, and they may overlap. A kind of change then waits for as long as one freeze that is on holds it back.

## While a freeze is on

- A bar at the top of every page says until when the freeze lasts and why, so that nobody wonders where an update stayed.
- The page lists what the freeze held back so far: what, for which cluster, node or test, and when it came up first and last.
- The pages of what waits say so where they show a next moment or a mode. A group of security updates shows the freeze as its reason and no next start; *Docker → Subnets* says that nothing is changed automatically for now.
- *End now* ends the freeze before its time, and what waited starts again by itself. *Withdraw* removes a freeze that has not started yet.

A freeze sends no notification and adds no attention point: it is something you chose, not a problem.

## Turning the plugin off

Everything goes by itself again at once, as if no freeze was on. A freeze that is on or planned stays stored, and counts again when you turn the plugin back on within its period.

## API

Under `/api/v1`, with the plugin on:

| Call | What it does |
| --- | --- |
| `GET /change-freeze` | The freeze that is on with what it held back, the planned ones, the last ten that are over, and the kinds a freeze can hold back. For every signed-in user |
| `POST /change-freeze` | Starts or plans a freeze (administrators): `ends_at`, and if you like `starts_at`, `reason` (200 characters at most) and `allow`, the kinds that still go. Without `allow` only the updates for actively exploited vulnerabilities go on. An empty list lets nothing through, and a list with every kind is refused |
| `POST /change-freeze/{id}/end` | Ends a freeze that is on, or withdraws a planned one (administrators) |

The kinds are `updates`, `security-updates`, `kev-updates`, `upkeep`, `agents`, `failover-tests`, `firewall`, `crowdsec`, `baseline`, `opnsense`, `zabbix-agent`, `zabbix-templates` and `docker-subnets`.

## In the event log

The event log gets a line when a freeze is planned or started, when a planned freeze begins, when someone ends or withdraws one and when one is over, with who did it. The line of the end says how many automatic changes waited.
