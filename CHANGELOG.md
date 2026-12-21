# Changelog

All notable changes to ClusterForge are listed here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and versions follow [Semantic Versioning](https://semver.org/):

- **MAJOR** — a change that needs manual steps or breaks the API or templates,
- **MINOR** — new features and new templates, with automatic migrations,
- **PATCH** — fixes only.

A release is published on GitHub (Releases → Draft a new release, tag `vX.Y.Z` on `main`). The release workflow then builds the images and attaches the agents; when the release has no notes, it fills them from this file (the `## [X.Y.Z]` section).

## [Unreleased]

## [0.22.0] - 2026-12-21

This release completes a large monitoring round: alarms that can be tested end to end, ping, website and SNMP devices in one step, richer OPNsense, Proxmox VE, PBS and database templates, service discovery, custom script items on Linux and on Windows (with the new Windows monitoring agent), discovery per subnet, data analysis and a 3D network map. Every monitoring proxy now signs in with its own key (security review CF-06, part 1), and false website alarms caused by queued proxy checks are fixed.

Migrations 00285 to 00289 run on start. **Update the agents** after the server (Nodes → *Update agents*) to use script items (agent protocol 74); older agents keep working without them. Monitoring proxies register their own key on their first start with the shared token; once every proxy has a key, turn the shared token off under *Monitoring → Proxies → Proxy keys*. On start the shipped templates move to version 3.7. Windows machines get the new agent from *Add device → Windows machine*.

### Added

- **Monitoring: test alarms per alert action.** A *Test alarm* button on the alert actions page sends a test through the same path as a real alarm and shows, per channel, whether it was delivered, or why it was held (quiet hours, muted, rate limit, bundled). The page also lists every notification channel with its last delivery and failures. Notification log entries and deliveries now carry a reference (problem id or test id) so an alarm can be traced end to end (`POST /monitor/actions/{id}/alert-test`, `GET /monitor/alert-deliveries`; migration 00285).
- **Monitoring: add a device with its checks in one step.** *Add device* now asks what to monitor (ping, a website, SNMP v1/v2c/v3) and links the shipped templates with the right host macros; SNMP community and passphrases are stored as secret macros (`POST /monitor/devices`).
- **Monitoring: accepted HTTP codes per website.** The *ClusterForge website* template has a `{$WEB.STATUS.OK}` macro (default `200-399`), so a site behind a LAN-only access list can be watched with `200-399,403` without a false "site returns an error". `count()` gained an `in` operator for such lists (shipped templates 3.4).
- **Monitoring: richer infrastructure templates (shipped templates 3.5).** *ClusterForge OPNsense* reads the firewall's local API through its agent: gateways (discovered, with state, packet loss and delay), stopped services, memory and pending firmware updates. *ClusterForge Proxmox VE* adds cluster quorum, HA resources in error and a discovered storage usage item per storage. *ClusterForge PBS* discovers the datastores (usage and days until full) and alerts when PBS cannot be read. *ClusterForge database* adds the total database size. No API keys in macros: ClusterForge uses its existing connections.
- **Monitoring: service discovery on agent hosts.** The *ClusterForge Linux-node* template discovers every systemd service that listens on a fixed port (from what the agent already reports) and raises a problem when one stops listening. Services can be skipped with `{$CF.SERVICE.IGNORE}`; dynamic ports are ignored (shipped templates 3.6).
- **Monitoring: custom items with scripts.** Write a `sh`, `bash`, `python3` or `node` script under *Monitoring → Scripts*, approve it, and use the item `cf.script[<name>,<args>]` (type agent) in any template; the agent runs it on the item's interval and the output is the value (JSON plus dependent items for several values). Scripts run as `nobody` unless marked privileged, only with the approved SHA-256, with timeout, CPU, memory and file limits, and can be switched off per node with `/etc/clusterforge/scripts.disabled`. See `docs/monitoring-scripts.md`. Needs the agent update (protocol 74); migration 00287.
- **Monitoring: Windows monitoring agent.** Windows machines get `cf-monagent`, a small agent that runs as the service *ClusterForge Monitoring Agent* and sends the values of its host to ClusterForge over HTTPS; it opens no port. *Add device → Windows machine* links the new shipped template *ClusterForge Windows* (CPU, memory, drives, automatic services, System event log errors, agent silence; shipped templates 3.7) and shows a one-line PowerShell install command with a key for that host only (stored as SHA-256, revocable per host). Custom checks are approved `powershell` scripts (`cf.script[...]`), run from memory as LOCAL SERVICE (or SYSTEM when approved so) in a job object with memory, process and time limits. Other keys: `windows.process.count`, `windows.perf`, `windows.net.listen`. The server image and the release assets include `cf-monagent-windows-amd64.exe` (signed in the agent manifest). Migration 00288. See [docs/monitoring-windows.md](docs/monitoring-windows.md).
- **Monitoring: discovery per subnet.** Rules under *Monitoring → Configuration → Subnets* let a monitoring proxy scan a network range (up to /22) on an interval with ping, chosen TCP ports and optional SNMP (v2c/v3), plus reverse DNS. Found devices can be added as hosts by hand or automatically (tagged `discovered=<rule>`, disabled after a configurable number of days away). New built-in items `cf.subnet.new[]` and `cf.subnet.up[]`. Migration `00289`; no agent update needed. See `docs/monitoring-subnets.md`.
- **Monitoring: data analysis.** New page *Monitoring → Data → Analysis* with anomalies (values compared with the same hour of the day or week, in robust standard deviations), forecasts (linear trend with the day a percentage reaches 100% or a disk/byte count reaches 0), correlation between items (changes compared with up to three steps of lag) and problems that regularly open together. New trigger functions `forecast()`, `timeleft()` and `anomaly()`. Read-only, within the hosts the user may see; no migration. See `docs/monitoring-analysis.md`.
- **Monitoring: 3D network map.** New page *Monitoring → Dashboards → 3D map*: one plane per network (VLAN from network discovery, subnet rule or proxy network), with hosts, discovered devices, clusters, firewalls and monitoring proxies colored by their worst open problem. Turn, zoom, search, problems-only and auto-rotate; drawn without a 3D library. `GET /api/v1/monitor/map3d`. No migration. See `docs/monitoring-map3d.md`.

### Security

- **Own key per monitoring proxy (review CF-06, part 1).** Monitoring proxies shared one token and one NATS user, so one proxy could take the checks of another. Each proxy now signs in with its own key (ed25519 nkey, kept in its state directory) and may only use its own subjects (`cf.mon.proxy.<name>.>`); the server picks a proxy for work any proxy may do instead of a shared queue. Existing proxies register their key once with the shared token and switch to it, without interruption. **Monitoring → Proxies → Proxy keys** shows the keys, approves a new proxy and revokes one (its connections close at once). When every proxy has a key, turn the shared token off there; the server refuses that while an alive proxy still lacks a key. Migration `00286`. The ClusterForge HA template keeps the key in `/var/lib/cf-clusterforge/monproxy`; `compose.yaml` in the new volume `monproxy`.

### Fixed

- **Monitoring: false "Site onbereikbaar" on websites that answer.** A monitoring proxy answered checks one at a time, so one slow website (or a ping sweep) held up the checks behind it until the server gave up on them; those items got no value and `nodata()` opened the problem on varying hosts while their last value was 200. The proxy now runs up to 64 checks at the same time, and when the proxy of a host does not answer, the server tries the check once on another proxy.
- **Monitoring: the ping sweep of network discovery is visible.** The sweep ran only when the OPNsense plugin was on, and its result was not kept. It now runs on every scan (every 5 minutes or with *Scan now*) also without OPNsense, and the network page shows per network when it last ran, through which proxy, how many addresses answered, or why it failed.
- **Monitoring: switchover comparison for all clusters.** *Compare* with *All clusters* asked Zabbix for every item of every host in one call, which could outlast the request, so the page showed nothing. Zabbix is now asked in batches of 50 hosts, four at a time, within 45 seconds; a Zabbix that is too slow gives a clear error, and the button shows that the comparison is running.

## [0.21.0] - 2026-12-21

This release fixes most findings of an independent security review (see *Still open from the security review* below) and adds monitoring dashboards with a free layout, import from Nagios, an OData feed and scheduled CSV and Parquet exports for BI tools and a cluster group for Proxmox hosts.

Migrations 00280 to 00284 run on start. **Update the agents** after the server (Nodes → *Update agents*): file sync keys are confined to their target directory, the agent can trust the server by its pinned key over HTTPS, and temperatures carry the sensor driver. Agents from before keep working with the updated server, also before they are updated. Then apply the templates once: on *ClusterForge zelf (HA)* this closes the metrics and log stores to other hosts, on PostgreSQL and media clusters it sets the cluster contract (SeaweedFS restarts, so plan a short window). Local sign-in and standalone installations are unchanged; see *Security* for the few cases that need a setting (reverse proxy addresses, an SSO issuer on `http://`, automatic fixes through import keys).

**Still open from the security review.** These findings are fixed only in part or not yet, and are planned for the next releases:

- CF-06: monitoring proxies still read the database and share one proxy token and one NATS user. Next: a key per proxy that can be revoked, a NATS user per proxy limited to its own subjects, and no database access on the proxy.
- CF-07 / CF-14: the sender protocol has no key per host (only `allowed_hosts`), and SSH host keys are pinned per check, not stored centrally.
- CF-08: the move export is not encrypted to the receiving node.
- CF-09: no notification on SSO link and unlink.
- CF-11: no one-time node tokens.
- CF-12: the NATS key, the monitoring proxy token, secret macros and the CSRF token are not sealed with the master key.
- CF-15: images are not signed and not pulled by digest.
- CF-16: no TLS for Galera and PostgreSQL between hosts, no etcd authentication, no VRRP firewall rule.
- CF-20: no separate operator role.

### Added

- Cluster group for Proxmox hosts: a new cluster type *Proxmox hosts* and a card on **Proxmox → Hosts** that creates the group (or adopts an existing template-less cluster that holds only Proxmox hosts) and adds every Proxmox host without a cluster (`GET`/`POST /api/v1/pve-hosts/group`). ClusterForge deploys nothing on it and nothing runs on the hosts; the firewall plans of the members then open corosync and rpcbind only to the other members instead of the LAN. Creating the group is refused while a host of a Proxmox connection has no agent, unless forced. The firewall plan of a Proxmox host without a cluster now warns that corosync is open to the LAN.
- Import from Nagios in ClusterForge Monitoring (**Monitoring → Configuration → Templates → Import**, `POST /api/v1/monitor/import/nagios`). Paste or upload the object configuration of a Nagios server; templates (`use`, `register 0`, additive `+`) are resolved first. Hosts match an existing node or device by name or address, the rest become devices in mode *CF only*; host groups and contact groups become tags and custom variables become user macros. Services for one host group go into a shared template linked to every member, the other services and the host check into a template per host. Common plugins are translated into items and triggers with their thresholds: ping/ICMP, HTTP(S) with content and certificate checks, TCP/SSH/SMTP/FTP/IMAP/POP/LDAP, DNS, SSL certificates, SNMP by numeric OID, and load, disk, swap and process checks run through NRPE or SSH (read by the ClusterForge agent). Every other check is listed in the report with the reason. Each contact group becomes an alert action, switched off, with its contacts' mail addresses in the report. A dry run writes nothing; importing again keeps earlier templates unless *replace* is chosen, and never touches templates of your own. Migration 00281 adds the template source `nagios`. No Nagios code or configuration ships with ClusterForge.
- Monitoring dashboards now have a free grid layout: panels are moved by dragging their title and resized from their corner. Six chart panels were added (time series, stat, gauge, bar gauge, table and pie) next to the existing ones. Chart panels read several series at once through `POST /api/v1/monitor/dashboards/query`, with item keys that accept `*` wildcards, per-point aggregation, thresholds, stacking, min/max and decimals, and problem and change annotations on the time axis.
- Dashboard variables (host, cluster, host tag value or a custom list, with multi-select and an "All" option) select the hosts of a panel and fill in `$name` in keys, labels and titles; panels can repeat per chosen value.
- The time range, variables and kiosk mode are kept in the address, so a view can be shared as a link; dashboards can be duplicated and exported to or imported from JSON, and each has its own default range and auto refresh. Drag on a chart to zoom in. Migration `00282` adds the dashboard settings and triples the stored panel heights for the finer grid.
- Read-only OData v4 feed of the monitoring data for Power BI, Excel and other BI tools at `/api/v1/monitor/odata/`, with the tables `Hosts`, `Items` (with the last value), `Problems` (with duration), `HourlyTrends` and `DailyTrends` (min, average and max). It supports `$filter`, `$select`, `$orderby`, `$top`, `$skip`, `$count` and server-driven paging; filters on time, host and key narrow what is read, and every table has a range and row limit to keep the data flow small. It needs an API token with the new scope `monitor.bi`, sent as a Bearer token or as the password of Basic authentication, which is what Power BI and Excel offer for an OData feed. See `docs/monitoring-bi.md`.
- Scheduled BI exports in ClusterForge Monitoring (**Monitoring → Dashboards → BI export**): write a table of the BI feed as a CSV or Parquet file every hour, day or week, with an optional OData filter. Trend tables export only the period since the previous run so the files stay small; each export keeps its last files (14 by default) in the database, so every server node can serve them. Admins download them on the page; BI tools read the newest file at `/api/v1/monitor/bi-files/{id}` with a `monitor.bi` token. Migration `00283` adds the export tables.

### Changed

- Monitoring SNMP traps on ClusterForge clusters: devices now send traps to the standard port UDP 162 on the cluster address. The monitoring proxy keeps listening on UDP 10162 as a non-root user, and its unit redirects UDP 162 to 10162 locally (IPv4 and IPv6) while it runs and removes the rule when it stops. Apply the *ClusterForge zelf (HA)* template again to get the new unit.
- Monitoring is a main tab in the top navigation, next to Overview, Infrastructure, Services, Maintenance and Security. It shows when the monitoring plugin is on and groups the pages in four menus: Problems (with alarm actions, noise, remedies and maintenance), Dashboards (with maps, services and reports), Data (latest data, logs, firewall logs, network) and Configuration (templates, hosts, inventory, access, switchover, proxies). The metrics charts under Overview are now called *Charts*.
- The monitoring plugin is now called *ClusterForge Monitoring* (key `clusterforge-monitoring`). Migration 00280 keeps whether it was on; the API still accepts the old key `monitoring`. Other monitoring systems are named only where ClusterForge imports from them or switches over from them.
- The template packs that were unmodified copies of official Zabbix templates are no longer shipped; the import packs list only the ClusterForge packs. Templates exported from your own system still import as before, and templates imported earlier stay. The shipped templates move to version 3.1 (only the wording of a few hints changes).
- ClusterForge Monitoring works on its own on an installation without Zabbix: new hosts (nodes and devices) start in mode *CF only* unless the Zabbix plugin is on and its API is set up, in which case they start next to Zabbix as before. Existing hosts keep their mode, and saving a host without a mode no longer resets it to Zabbix.
- Temperatures per sensor chip in ClusterForge Monitoring (shipped templates 3.3). The agent now adds the driver name (`coretemp`, `nvme`, `acpitz`, ...) and the sensor's own label (*Package id 0*, *Core 3*, *Composite*) to every temperature, so the temperature chart shows "coretemp Package id 0" instead of "hwmon6 temp1"; for agents that are not updated yet the chart takes the driver name from the chip list. The *ClusterForge Linux-node* template discovers the chips of each node and alarms per chip (*Temperatuur hoog: coretemp*) against `{$TEMP.MAX}`, which can now be set per host and per chip with a macro context such as `{$TEMP.MAX:"nvme"}`. New items `sensor.temp.max[<chip>]` and `sensor.temp.max.source[<chip>]` show the hottest sensor overall or per chip. Containers still measure nothing, so each Proxmox host reports its temperature once. Agent update recommended for the sensor labels.

### Security

- **Internal cluster APIs closed to app containers (cluster contract).** SeaweedFS on media clusters ran without authentication and bound to all addresses. etcd has no authentication, and app containers could reach etcd, the SeaweedFS master and the volume server on their own node. Through Docker's masquerading they could reach every SeaweedFS and etcd port on the other nodes, where the traffic looks like it comes from a cluster member. A server-side request forgery in an app could therefore read, write or delete every stored file and change the PostgreSQL configuration.
  - SeaweedFS gets `/etc/seaweedfs/security.toml`: JWT keys for writing and reading on the volume servers and on the filer HTTP API, and a guard that allows the master and volume admin API only from localhost and the cluster nodes. The keys are derived per cluster from the cluster's secrets and are the same on every node.
  - Patroni's REST API accepts changes only from localhost and cluster members (`allowlist`, `allowlist_include_members`), in addition to the existing password.
  - The firewall plan of media clusters no longer lets container networks reach etcd (2379), the SeaweedFS master (9333) or the volume server (8081) on the own node. Only PostgreSQL and the read-only Patroni status stay open.
  - New `DOCKER-USER` rules on every node of a PostgreSQL or media cluster reject connections from Docker bridges to etcd, Patroni and SeaweedFS on the cluster nodes and the VIP. A systemd unit sets them again after every Docker start.
  - A new security check, *Cluster contract*, reports per node when SeaweedFS runs without keys (critical) or a firewall plan lets containers reach one of these ports (high).
  - The contract is documented in `docs/cluster-contract.md`.

  Applying the templates restarts SeaweedFS and the SeaweedFS mount on media clusters, because of the new keys, so plan a short maintenance window. Patroni only reloads.
- **Stricter read-only check for commands on production.** A script that only reads skips the typed confirmation and the one-production-cluster-at-a-time rule. The check could be fooled: `env` ran any program, a single `&` was not a separator, and `sort -o`, `uniq IN OUT`, `date -s`, `hostname NAME`, `dmesg -C`, `journalctl --vacuum-*` and `curl -XDELETE` counted as reading. `env` is no longer a reading command, `&` separates commands, and these commands now have argument rules (curl options are matched inside option clusters and by prefix). Such scripts ask for the confirmation again.

- **Node file content only for administrators (review CF-01, High).** The live diff and the node-to-node compare of the configuration-files plugin returned file content, read as root on the node, to read-only users and to API tokens with only `ai.read`. Both routes now need the administrator role. The version diff still shows a viewer which files changed and how many lines, without the content. Postfix SASL maps, `*.psk` files, PPP and davfs2 secrets, exim client passwords, ssmtp and WireGuard files now count as secret files, and the masking also covers `PresharedKey`, `AuthPass`, `bindpw`, `<ldap_bindpw>`, `<tls>` and settings whose name ends in `key`.
- **AI read proxy is an allow list (review CF-19).** A token with `ai.read` reads only the parts of the API that are listed as readable; a route added later stays closed until it is listed, and a test fails when a GET route has no decision. Configuration files and backups, saved commands, the database console, crash reports, the audit log and the self-hosting move are closed to AI tokens.
- **Less for read-only users (review CF-11, CF-20).** `/users` returns only the own account to a viewer, node facts leave out `machine_id` (enrolment uses it to recognise a node), and saved command scripts are shown with passwords and tokens masked.
- **File sync keys confined to their target directory (review CF-02).** The receiving side of a file sync (`cf-agent sync-receive`) accepted any group of short rsync options. Some of them change how rsync treats paths and links, and `-s` (`--protect-args`) makes the server read its real arguments from the connection, so the checks on the target directory and on `--delete` no longer described what rsync would do. The receiver now accepts only an explicit list of option letters taken from rsync's own `rrsync` helper, and refuses `s`, `K`, `L` and `k` as `rrsync` does for a restricted directory. Needs the agent update on the receiving nodes.
- **Agents can enrol and update over HTTPS without a reverse proxy (review CF-03).** The default agent address was plain `http://`, so enrolment tokens and downloaded agent binaries crossed the network unprotected, and session cookies were sent without the `Secure` flag on such installations. The server now has a built-in HTTPS listener on port 8443 (`CF_TLS_LISTEN`) with the self-signed NATS certificate, and agents can pin its public key: `agent.sh` and `ct-template.sh` take `--fingerprint sha256//...`, `cf-agent enroll` takes `-fingerprint`, and *Switch agents* passes the pin to agents (protocol 73). Deployments and Proxmox bootstraps put the pin in `enroll.json`. Settings → Agent address shows the HTTPS address and pin, offers to use it, and warns while agents use plain HTTP. Requests over HTTPS always get secure cookies. The default agent address stays as it is, so existing agents keep working; switching is a choice of the administrator.
- **Moving ClusterForge no longer puts the one-time key in URLs or logs (review CF-08).** The new node fetches the export with the key in an `Authorization` header, the request log redacts the old path form, each part of the export (master key, dump, metrics) can be downloaded only once per move, and on the HTTPS listener the transfer is pinned to the server key.
- **Metrics and log stores of the ClusterForge cluster closed to the LAN (review CF-04).** On the *ClusterForge zelf (HA)* template, VictoriaMetrics (8428), the trends (8429) and VictoriaLogs (9428) listened on every interface without a login, and the firewall catalogue opened them to the LAN. They now ask for a login (new parameter *store_login*, on by default; user `cf`, password derived from the cluster's secrets), and the firewall plan of the template allows them, together with etcd, Patroni and PostgreSQL, only from the cluster nodes. `vm.yaml` and `mon.yaml` are now mode 0600, a changed `vm.yaml` restarts VictoriaMetrics, and mirror URLs in the server log no longer show the password. A Grafana that reads VictoriaMetrics directly needs basic auth (see `docs/cluster-contract.md`) or *store_login* switched off. Apply the template again to get the change.
- **Cluster contract extended (review CF-04, CF-16).** Galera (4567, 4568, 4444) and the three stores are now part of the cluster contract: app containers must not reach them, and a new *Medium* finding reports when a firewall plan opens etcd, Galera or the stores to the LAN.
- **Unauthenticated monitoring inputs tightened (review CF-07).** The sender protocol (TCP 10151), SNMP traps and syslog take data without a login, and such values could open problems and start automatic remedies.
  - A trapper item with an empty *Allowed senders* now accepts values through a proxy only from the address of the host itself. Values sent with an API token (`POST /api/v1/monitor/sender`, scope `monitor.send`) are accepted as before. To accept anyone, put `0.0.0.0/0, ::/0` in *Allowed senders*. **Check scripts that send for another host through `zabbix_sender`.**
  - A trigger that reads a trapper or syslog item never starts a remedy by itself; the run is recorded as skipped and the remedy waits for a click.
  - The sender receiver refuses messages over 1 MiB before reserving memory (was 16 MiB) and allows at most 8 connections per source address. SNMP traps are handled at most 64 at a time; the rest is dropped and counted.
  - The *ClusterForge zelf (HA)* template gets the parameters *snmptrap_communities* (communities the proxy accepts; empty accepts any, as before) and *syslog* (on by default).
- **Sign-in throttling no longer lets others lock an administrator out.** Failed attempts now count per user name and address together (10 in 15 minutes block that name from that address); the name alone is blocked only after 50 failures. Sign-in, SSO starts, wrong API tokens and wrong import keys have separate budgets per address. `CF_TRUSTED_PROXIES` lists the reverse proxies whose `X-Forwarded-For` counts, and the server warns when `CF_TRUST_PROXY_HEADERS` trusts every client. `clusterforge-server user unblock` lifts a block from the command line.
- **Linking an Authentik identity needs the local password.** Linking started with a plain link that any site could open for a signed-in user. It now starts with a request that carries the CSRF header and the local password, and returns a one-time address for this session, valid for two minutes.
- **SSO accepts HS256 tokens only from providers that sign with nothing else, and `http://` issuers only on localhost.** With HS256 anyone who knows the client secret can create a token that passes. An `http://` issuer on another host needs `CF_OIDC_ALLOW_HTTP=true`; check your SSO settings before updating if your issuer uses `http://`.
- **A general enrolment token no longer takes over an existing node.** Enrolling with a general token and the host name of a node that has an active agent was allowed when the machine id matched, but the machine id is no secret. Such a node now needs a token for that node (Nodes → the node → Install agent). New nodes and nodes without an active agent enrol as before.
- **TOTP secrets are encrypted with the master key.** The second-factor secrets of local accounts were stored in plain text, so a copy of the database was enough to generate codes. With `CF_MASTER_KEY` set, new secrets are sealed with it and existing ones are sealed once at start-up. Without a master key nothing changes. Note: after this update, going back to an older version makes second-factor codes fail for accounts with a sealed secret; use the recovery flow (`clusterforge-server user reset`) if you ever downgrade.
- **SSH checks can pin the host key.** `ssh.run` items trusted the first host key they saw and forgot it when the proxy restarted. An item can now set `host_key` to the expected fingerprint (`SHA256:...`, as `ssh-keygen -lf` shows it); only that key is accepted. Without a pin the proxy logs the first fingerprint it sees, so it can be copied into the item, and a changed key is refused with both fingerprints in the error.
- **JavaScript preprocessing has a memory limit.** JavaScript steps of monitoring items run inside the server and could use unlimited memory for five seconds. A step is now stopped when the heap grows by more than 256 MiB while it runs, input and output values are capped at 4 MiB, and at most four steps run at once.
- **Monitoring host-group limits also cover logs, dashboards and services.** A read-only user limited to host groups could still search the logs of every host and open dashboards, services, the network view, noise statistics, remedy runs, actions, proxies, maintenance windows, mutes and scheduled reports. These views cannot be filtered per host yet, so they now answer 403 for a limited user; unlimited users and administrators see them as before.
- **Release and CI workflows pin every action to a commit.** The release workflow, which holds the agent signing key, used actions by moving tags. All actions in `release.yml` and `ci.yml` are now pinned to a commit (Dependabot keeps them current), the release workflow grants permissions per job instead of to the whole workflow, and a manual run refuses to rebuild a version that already has images from another branch or commit.
- **Import keys no longer start automatic fixes unless allowed.** A scan uploaded with an import key could block a `.git` directory in a proxy host or give a TrueNAS a new SNMP community, although the key is meant only for reporting. Automatic fixes are now a permission per import key (*allow automatic fixes* on the scans page), off for new and existing keys; the key is recorded as the actor of the change, and an address gets at most three automatic fixes a day. Uploads in the web interface still fix automatically. Migration `00284`.

### Fixed

- Monitoring false alarms in the shipped templates (version 3.2):
  - *VIP op meer dan één node (split-brain)* counted all VIPs of the cluster together, so an application VIP and a database VIP on different nodes looked like a split-brain. It now counts per VIP (new item `cf.vrrp.vip.nodes.max`); the macro `{$CF.VIP.COUNT}` is gone.
  - *ClusterForge-dienst staat stil op deze node* and *Compose-project … draait niet helemaal* fired on standby nodes, where the server does not run on purpose. The first now only counts on the node with the main VIP (`cf.vip.main`); a Compose project that is fully stopped on a node without the main VIP is a standby (`cf.docker.project.standby[]`). A partly running project still alarms.
  - *Temperatuur hoog* fired on every LXC container, which reads the sensors of its host. `sensor.temp.max` gives no value in a container; the host itself still alarms.

## [0.20.0] - 2026-12-21

Monitoring reaches the remaining agentless item types and opens up to existing tools: secret macros, SSH and Telnet, database queries, IPMI sensors, Java applications through Jolokia and VMware vSphere, a compatible JSON-RPC API for dashboards and scripts, and base templates written for ClusterForge.

There are no migrations and no agent update is needed. The new item types run in the monitoring proxy, which is part of the server binary, so updating the server is enough. On start the shipped templates move to version 3.0: *ClusterForge Linux-node* then builds on the new *ClusterForge Linux-basis*. If you added items or triggers of your own to the imported *Linux by agent* template and want to keep them, link that template to the hosts yourself.

### Added

- Monitoring secret macros: a macro on a host or template can be marked secret (`!{$NAME}=value` in the editor). Its value is stored but never sent back by the API or shown in the UI; saving without a new value keeps the old one. Item parameters that hold passwords or keys are masked the same way.
- Monitoring SSH and Telnet items (types `ssh` and `telnet`): the monitoring proxy runs a command on the device and stores its output, with password or private-key login. The SSH host key is pinned on first contact per address, and a changed key fails the check. Imported templates keep their SSH and Telnet items.
- Monitoring database items (type `odbc`): `db.odbc.select`, `db.odbc.get` and `db.odbc.discovery` run a query on PostgreSQL or MySQL/MariaDB from the monitoring proxy, in a read-only transaction with a timeout. The connection comes from an ODBC-style connection string or a URL, with the password in a secret macro. ODBC data source names (DSN) are not supported. Imported templates keep their database items.
- Monitoring IPMI items (type `ipmi`): the monitoring proxy reads a sensor of a server's management controller over IPMI 2.0 (RMCP+), such as temperatures, fans, voltages and power supplies, by the sensor name in the item, and `ipmi.get` gives all sensors as JSON for discovery. Credentials come from the host macros `{$IPMI.USER}`, `{$IPMI.PASSWORD}` (secret), `{$IPMI.PORT}`, `{$IPMI.PRIVILEGE}` and `{$IPMI.ADDRESS}`. Imported templates keep their IPMI items.
- Monitoring JMX items (type `jmx`): the monitoring proxy reads MBean attributes of a Java application through a Jolokia agent (`jmx[object,attribute]`, including nested values with `attribute.path`), and `jmx.discovery` / `jmx.get` list MBeans or attributes for discovery. The Jolokia address comes from the item or the host macro `{$JMX.JOLOKIA.URL}`, by default port 8778 on the host. Plain JMX over RMI is not supported. Imported templates keep their JMX items.
- Monitoring VMware items: the monitoring proxy reads vCenter or ESXi through its API for simple items with a `vmware.*` key: version, hypervisors (CPU, memory, uptime, status, hardware, cluster), virtual machines (CPU, memory, power state, uptime, storage) and datastores (size, free space), with discovery of hypervisors, virtual machines and datastores. One inventory read per endpoint serves all items for a minute. A self-signed endpoint is pinned with the macro `{$VMWARE.THUMBPRINT}` instead of skipping certificate checks.
- Compatible monitoring API: a JSON-RPC 2.0 endpoint with the methods, parameters and field names of the Zabbix API, so dashboards (such as the Grafana data source), scripts and integrations written for it keep working against ClusterForge (`POST /api/v1/monitor/jsonrpc`, also `/api_jsonrpc.php`). It reads host groups, hosts, templates, items, history, triggers, problems, events and maintenance windows, and can acknowledge and close problems. It uses API tokens with the new scopes `monitor.api` (read) and `monitor.ack` (acknowledge); see `docs/monitoring-api.md`.
- Monitoring base templates written for ClusterForge (shipped templates 3.0): *ClusterForge Linux-basis* (CPU, load, memory, swap, uptime, disk I/O, and per discovered file system and network interface its usage, inodes, traffic and errors, all from the ClusterForge agent), *ClusterForge ICMP-ping* (reachability, packet loss and response time from the monitoring proxy) and *ClusterForge SNMP-apparaat* (MIB-2 system values and, per interface that is administratively up, status, traffic and errors). New built-in keys `vfs.fs.discovery` and `net.if.discovery` discover file systems and interfaces from the agent's facts.

### Changed

- *ClusterForge Linux-node* now builds on *ClusterForge Linux-basis* instead of the imported *Linux by agent* template, which is no longer imported automatically. A copy imported by an earlier version stays but is no longer linked through *ClusterForge Linux-node*; link it to hosts yourself if you want to keep its items. The official templates remain available as import packs.

## [0.19.0] - 2026-12-21

Monitoring grows from alerting into a full overview: business services with an SLA, network maps, a host inventory, availability and top-problem reports (also on a schedule), and read-only users that can be limited to their own host groups.

Migrations 00275 to 00279 run automatically on start. No agent update is needed, and nothing changes for existing users until an administrator sets a host-group limit; hosts start in inventory mode *automatic*.

### Added

- Monitoring services and SLA: business services in a tree above the hosts (page *Monitoring → Services*, API `/monitor/services`). A service is down when an open problem carries its tags (host tags, role, cluster, environment) from a minimum severity, or through its parts: when any part is down, or for redundant parts only when all are. Each service shows its state now and its SLA over 7 and 30 days against a target. `/monitor/services/{id}/sla?days=` gives the downtime periods with the problems behind them. Problems held back by a maintenance window do not count. Migration 00275.
- Monitoring access per host group: an administrator can limit a read-only user to the hosts with certain tags (such as `hostgroup=Network`) or of certain clusters, and let that user acknowledge and close problems of those hosts (page *Monitoring → Access*, API `/monitor/access`). Hosts, problems, latest data, graphs, discovery and problem logs outside the limit are hidden; a user without a limit sees everything, as before, and administrators always do. Migration 00276.
- Monitoring network maps: hosts, clusters, services, other maps and text labels on a canvas, coloured by their worst open problem, with links that can follow the state of their ends (page *Monitoring → Maps*, API `/monitor/maps`). A map can be laid out from the clusters and their hosts, then edited by dragging; an element pointing at another map opens it and shows the worst state inside. Read-only users with a host-group limit see hosts outside it as hidden. Migration 00277.
- Monitoring host inventory: the 70 inventory fields known from Zabbix (type, OS, hardware, serial numbers, MAC addresses, location, contacts, site, dates, ...) per host (page *Monitoring → Inventory*, API `/monitor/inventory` and `PUT /monitor/hosts/{id}/inventory`). In mode *automatic* the facts of the ClusterForge agent (OS, kernel, architecture, virtualization, CPU and memory, MAC addresses, networks, gateway) and items with `params.inventory_link` fill fields, and those win over what was entered by hand; mode *manual* shows only hand-entered values. Imported templates keep the inventory link of their items. Migration 00278.
- Monitoring reports (page *Monitoring → Reports*): availability per host and the problems that came most often over a period, filtered by severity and host tag, with a CSV download (API `/monitor/reports/availability` and `/monitor/reports/top`). Scheduled reports send a summary of the last week or month (availability, most frequent problems, or services and their SLA) through the chosen notification channels on a fixed day and hour, or at once with *Send now* (API `/monitor/reports/scheduled`). Problems in a maintenance window do not count. Migration 00279.

## [0.18.0] - 2026-12-21

Monitoring gets what is needed to move off Zabbix host by host: maintenance windows, values sent in by scripts and devices, SNMP traps, more notification channels and a side-by-side comparison with a switch per host group that can be undone. The firewall plan of Proxmox hosts no longer keeps changing.

Migrations 00272 to 00274 run automatically on start; 00272 renames templates imported earlier to the ClusterForge names. No agent update is needed. On ClusterForge HA clusters, apply the *ClusterForge zelf (HA)* template again to start the new receivers on the monitoring proxy (sender protocol on TCP 10151, SNMP traps on UDP 10162). Nodes whose automatic firewall apply was paused keep their pause until it is resumed.

### Added

- Monitoring maintenance windows: one-time, daily, weekly or monthly periods (by day of the month or the first to last weekday) for hosts, clusters or host tags, with an optional time zone and validity range. Problems in a window open held back and alert when it ends if they are still there; a window without data collection also drops the values of its hosts. New page *Monitoring → Maintenance* and API `/monitor/maintenances`; migration 00273.
- Notification channels for Gotify (with priorities), Mattermost and Microsoft Teams (Adaptive Card through a Teams workflow), next to ntfy, Discord, Slack, Telegram, mail and the own webhook. Monitoring alert actions can send to them.
- Monitoring SNMP traps: the monitoring proxy receives SNMPv1 and v2c traps (UDP 162 on the Docker host, UDP 10162 on ClusterForge clusters; optional community list in `CF_MON_SNMPTRAP_COMMUNITIES`) and keeps them on the `snmptrap[<regex>]` items of the host with the sender's address, or on `snmptrap.fallback` when nothing matches, as in Zabbix. Imported templates keep their SNMP trap items.
- Monitoring trapper items: scripts and devices send values in instead of being polled. Values come in through `POST /api/v1/monitor/sender` (API token with the new scope `monitor.send`) or through the sender protocol of Zabbix on the monitoring proxy, so `zabbix_sender` keeps working (port 10151 on the Docker host and on ClusterForge clusters; `CF_MON_SENDER_ADDR`). An item can limit its senders to addresses and networks. The proxy statistics in the API count received and refused values.
- Monitoring switchover from Zabbix: a new page *Monitoring → Switchover* compares per host the open problems (matched by name) and the items with a value in the last 15 minutes in Zabbix and in ClusterForge, and says which hosts are ready for mode *CF only*. Hosts move to another mode one by one, per cluster or per tag (host groups from Zabbix are the tag `hostgroup`), optionally only the ready ones, with a preview first; every switch keeps the previous mode and can be undone. API `POST /monitor/switchover/compare` and `POST /monitor/switchover`; migration 00274. Zabbix itself is not changed.

### Changed

- Monitoring uses its own names: imported templates call the "Zabbix agent" simply the agent (for example *Linux by agent*), and the screens speak of item keys, trigger expressions and base templates. Templates imported earlier are renamed by migration 00272. Zabbix is only named where you import or migrate from it.
- The JSON of the own webhook channel now carries the problem key, whether the problem is resolved, the problem id and the priority (1-5), so a receiver can open and close its own tickets.

### Fixed

- **Firewall: the plan no longer keeps changing between rounds.** Listening ports and rule groups are now put in a fixed order before the plan hash is taken, and UDP sockets of unknown software in the ephemeral range (32768 and up) are treated as client ports instead of services. Both made the plan differ on every round, which ran automatic apply three times an hour and stopped it with "the plan keeps changing".
- **Firewall: rpcbind and corosync are recognised.** On Proxmox hosts, rpcbind (111/tcp+udp) and corosync (5404-5412/udp) are no longer shown as unknown software open to the whole LAN: they are open to the other cluster members only, and fall back to the LAN when no members are known so a Proxmox cluster is never cut off. On an NFS server, 111 stays open to the LAN for the clients. A socket that systemd holds for these services is recognised by its port.
- **Firewall: the "plan keeps changing" message is cleared** once its one-hour pause is over, instead of staying on the node after the pause.

## [0.17.0] - 2026-12-20

Monitoring templates are now built on the official Zabbix templates and extended with what ClusterForge already knows, and media gets a ZFS actions API for its disk management.

Migration 00271 runs automatically on start. **Update the agents** after the server for the new Linux agent keys. The shipped monitoring templates move to version 2.0 and are replaced on start; links and host macros stay. Coming from 0.14.x, this one update also runs the migrations of 0.15.0 and 0.16.0 (00259 to 00270) and brings the agent changes of both.

### Added
- **ZFS actions API** (plugin ZFS, for the disk management of media). There is a new API token purpose, *ZFS actions* (scope `zfs`, all clusters), with three routes:
  - `GET /api/v1/zfs/hosts` lists the Proxmox hosts with an agent.
  - `GET /api/v1/zfs/hosts/{node}` reads the pools with their devices, the datasets, the snapshots and the ARC of one host.
  - `POST /api/v1/zfs/hosts/{node}/actions` runs one action from a fixed list: scrub, create or destroy a snapshot, add a vdev, attach, replace or expand a disk, add a log, cache or special device, remove a log or cache device, autoexpand/autotrim, create a dataset or set its properties, set the ARC limit, import a pool that another system (such as TrueNAS) exported, and bind a dataset into a container read-only or read-write.

  Every action is checked against a fresh state of the host and can be a dry run. Nothing passes `-f`. A new disk must be an empty whole disk, checked again on the host. There is no free shell and no way to destroy a pool or a dataset. Every run is logged as `zfs.action_done` or `zfs.action_failed`. See `docs/zfs-actions.md`.
- **Official Zabbix templates** *Linux by Zabbix agent*, *Proxmox VE by HTTP*, *Network Generic Device by SNMP* and *OPNsense by SNMP* (Zabbix 7.0, unmodified, AGPL-3.0) ship as import packs. They import without losses except graph prototypes and SNMP traps.
- **Linked templates**, as in Zabbix: a template can bring other templates along on every host it is linked to; the linking template's macros win.
- **Low-level discovery overrides**: skip, disable, re-prioritise or tag prototypes per discovered thing.
- **Items from what the agent already reports**: pending (security) updates, reboot and kernel pending, package list age, agent-detected faults, hung processes and mount points, local certificates, fullest file system, app checks (with discovery), Docker Compose projects (with discovery), keepalived state and VIPs, services and listening ports.
- **Database items** for PostgreSQL and MariaDB from the agent metrics: up, primary, connections against the maximum, replication lag, cache hit ratio, transactions, and Galera sync, size, receive queue and flow control.
- **New shipped templates**: *ClusterForge LXC-container*, *ClusterForge VM*, *ClusterForge database* and *ClusterForge zelf (HA)*, with cluster triggers for split-brain, a missing primary and a missing VIP.
- Agent keys `system.cpu.intr`, `system.cpu.switches`, `system.users.num`, `system.sw.packages.get` and `vfs.file.cksum`; `fuzzytime()` in trigger expressions; `zabbix[host,agent|snmp,available]`.

### Changed
- *ClusterForge Linux-node* links *Linux by Zabbix agent* (imported automatically when missing) and keeps only what Zabbix does not measure; *ClusterForge Proxmox VE* links *ClusterForge Linux-node*.
- The Proxmox API items of *Proxmox VE by HTTP* are answered through ClusterForge's own Proxmox connection: no API token in macros.

### Fixed
- Zabbix import: user macros whose context holds braces, and divisions between two item functions, no longer drop the trigger.

## [0.16.0] - 2026-12-20

This release adds a monitoring plugin that can take over from Zabbix: templates, items, triggers, problems and alert actions inside ClusterForge, fed by the agents that are already installed. Zabbix keeps running next to it; hosts switch over one at a time. The plugin is off by default.

Database migrations 00259 to 00269 run automatically on start. **Update the agents** after the server: agent items, filesystem and service discovery and the DNS/NTP checks need agent protocol 72; older agents keep working, but those items report "agent too old". The monitoring proxy runs on every ClusterForge node with the Compose profile `monitoring`, together with VictoriaLogs and a second VictoriaMetrics for hourly trends.

### Added
- **Monitoring plugin** (*Monitoring*, off by default). Templates with items, triggers and macros; problems with severity 0-5, acknowledge and close; trigger expressions in Zabbix syntax evaluated every 10 seconds under an advisory lock, so only one server instance evaluates at a time.
  - **Monitoring proxy** (`clusterforge-server monproxy`): runs active checks (ICMP, TCP, HTTP and HTTPS, TLS certificate age, DNS, NTP, web scenarios, SNMP v1/v2c/v3) on every ClusterForge node. It talks to the server only over NATS (`cf.mon.*`, pinned certificate). Hosts are spread over the live proxies; a proxy that reports a network serves the hosts in it (most specific prefix wins).
  - **Built-in items** from data ClusterForge already has: agent heartbeat, failed units, Proxmox resources and tasks, Proxmox Backup Server, OPNsense, certificates and backup age. Six shipped templates (*ClusterForge*, certificates and backups, OPNsense firewall logs, network discovery, ClusterForge logs, self-monitoring), never linked automatically.
  - **Agent items**: native Zabbix keys (`proc.num`, `net.tcp.listen`, `vfs.file.*`, `systemd.unit.info`, `system.*`, ...) and existing `UserParameter`s from the Zabbix agent configuration, run as the `zabbix` user with a 3-second limit. `system.run` is always refused.
  - **Low-level discovery** with filters, global regular expressions, JSONPath macros and lifetime for lost entities; discovery for filesystems, network interfaces, block devices, CPUs, systemd units and SNMP walks.
  - **Preprocessing**: all Zabbix step types including JavaScript (5-second limit), Prometheus, CSV, JSONPath, SNMP walk steps and error handlers; dependent and calculated items; value maps.
  - **Cluster triggers** over all nodes of a cluster, with suppression during tasks, maintenance and quiet hours, and alarms that were held back shown afterwards.
  - **Noise control**: problems grouped per trigger, mute until, auto-close after 14 days and a weekly noise report.
  - **Alert actions** (*Monitoring → Actions*): conditions on severity, host, template and tags; channels per action, including the new **email** channel through the mail relay; escalation steps, repeats, and messages on acknowledge and recovery. A default action *All problems* keeps the previous behaviour.
  - **Zabbix import and migration**: import Zabbix template exports (YAML, XML or JSON) with a dry run and a test run against a host, or migrate templates and hosts directly from the Zabbix API (`POST /monitor/migrate/zabbix`). SNMP interfaces become `{$CF.SNMP.*}` macros.
  - **Dashboards** (*Monitoring → Dashboards*) with problem, graph and latest-value widgets.
  - **Graphs and trends**: raw values for 90 days, hourly trends for 2 years, with markers for problems and cluster changes; baseline deviation and *disk full in N days* keys.
  - **Remedies**: a command per trigger that runs as a ClusterForge task, manually or automatically, with a snapshot first, never automatically on production, at most three per host per day and paused after three failures.
  - **Self-monitoring**: a dead man's switch through a scheduled ntfy message, proxy and engine health, and `GET /monitor/health`.
- **Firewall logs plugin**: the monitoring proxy receives OPNsense filter logs over syslog (UDP and TCP 5514) into VictoriaLogs. *Monitoring → Firewall* searches them; a button sets the syslog destination on OPNsense.
- **Network discovery plugin**: every 5 minutes, new devices per firewall and VLAN from the ARP/NDP tables and DHCP leases, with an optional ping sweep through the proxy.
- **Monitoring logs plugin**: rules that keep node journal lines (warning and error by default) in VictoriaLogs, searchable per problem.
- **Monthly restore test of the nightly database dumps**: each database is restored into a temporary copy, its tables and rows are counted, and the copy is dropped. A failed test fails the job and notifies. Templates can expose the date of the last good test (cssthema shows it).
- `/.well-known/security.txt` (RFC 9116), pointing to private vulnerability reporting.
- A language button (`EN` / `NL`) in the top bar.

### Changed
- *Maintenance → Resources* answers at once with the last proposals and recomputes in the background.
- The Proxmox backups page serves storage listings from a 3-minute cache that refreshes in the background, so it no longer waits 5 seconds per Proxmox Backup Server datastore.

### Fixed
- Automatic package updates no longer time out waiting for a node that was already offline before the update started.
- Firewall apply no longer loops on Proxmox hosts with NFS storage: short-lived RPC client ports (`showmount`, `mount.nfs`, ...) are not planned, and a braked node is no longer reported as "the plan keeps changing".
- CrowdSec is never planned or applied on OPNsense, TrueNAS or FreeBSD nodes; manual apply explains why.
- *OPNsense → HA* shows the drift with a warning when the CARP roles are wrong, instead of an error.
- TrueNAS update checks use `update.status` first (TrueNAS 25.10 and later), so the page no longer logs a 502.

### Security
- API responses carry `Cache-Control: no-store`.
- Monitoring proxy checks verify TLS certificates; the certificate age check reads the certificate without trusting it, and TLS 1.2 is the minimum.

## [0.15.0] - 2026-12-20

This release follows a review of the GUI and of the Zabbix setup. Its theme is less noise: alarms and badges only where something is really wrong, and ways to say "this is off on purpose" or "I know, not now".

No database migration. An agent update is recommended for the `.env` permission fix below. The Zabbix pack *ClusterForge zelf (HA)* is redeployed automatically (version 1.2).

### Added
- **Decommission clusters and nodes from the GUI.** The cluster page has *Decommission cluster* and the node page has *Decommission*; *Back in service* reverses either. A cluster whose nodes are all decommissioned is hidden from the cluster list and tiles, with a link to show them. `GET /clusters` returns `active_node_count`.
- **Service down: Off on purpose.** A stopped guest gets a button that turns *Start at boot* off in Proxmox, so it no longer counts as down. New VM actions `onboot_off` / `onboot_on`.
- **Service down: Mute until.** Any line can be muted for 4 hours up to 30 days, with a reason (`POST /service-down/mute`).
  - A muted line leaves the red bar, *What should I do* and push notifications. No false "works again" is sent.
  - It shows under *Snoozed*, where it can be brought back early.
- **Node page:** a *Last hour* card with small charts of CPU, memory, disk and network.
- **What should I do:** orange lines open for more than a week move to a folded group *Open for more than a week*. Red lines always stay under *Do now*.

### Changed
- **Menu badges count only red items** (down, critical). Orange items stay in *What should I do* but no longer fill the menu with 99+.
- Clusters and Nodes: drift and an old backup still show in the *Attention* column. They no longer count in the tiles or in the *Only with attention* filter. Decommissioned nodes are hidden from the node list unless you filter on them.
- **Cluster page in six tabs.** The row of about 25 jump links is replaced by six tabs: Overview, Configuration, Network, Backup & recovery, Charts and History. The open tab is kept in the URL (`?tab=`).
- **Chart legends** show the last, lowest and highest value of the period when the cursor is not on the chart, instead of "–".
- **Zabbix proxy assignment.** With the proxy setting left empty, hosts are spread over the online Zabbix proxies instead of landing on the Zabbix server.
  - Rendezvous hashing keeps each host on the same proxy.
  - Every 15 minutes, managed hosts that Zabbix monitors from the server are moved to their proxy.
  - `-` keeps the server; a proxy name pins every host to that proxy.
- **Accessibility.** In light mode, secondary text now uses `slate-500` instead of `slate-400`, which raises the contrast from 2.9:1 to 4.8:1 (WCAG AA). All tab bars support the arrow keys and Home/End, and toggle groups use `aria-pressed`.

### Security
- **Agent:** a new Docker stack file named `.env` (or ending in `.env`) without an explicit mode is now created `0600` instead of `0644`, so passwords and tokens in it are no longer readable by every local user on the node. Other files keep `0644`; existing files keep their permissions.
- **Dependencies:** `golang.org/x/net` 0.65.0, `klauspost/compress` 1.21.0 and `kin-openapi` 0.154.0, and the Go toolchain is set to 1.26.12. `govulncheck` reported 37 vulnerabilities reachable from the code before; it now reports none.
- **Web interface:** placeholders and help texts use documentation addresses (`192.0.2.x`) instead of addresses from a real private network.
- **CI:** CodeQL, govulncheck, Semgrep, Trivy (dependencies, configuration and the container image), OpenSSF Scorecard and an OWASP ZAP baseline scan of a throwaway instance now run on every pull request or weekly. All actions are pinned to commit SHAs.

### Fixed
- Zabbix pack *ClusterForge zelf (HA)*: *postmaster without Patroni* no longer fires on healthy nodes. Patroni normally starts PostgreSQL under PID 1. The collector now uses the agent's rule: Patroni reports a state other than running and is not the primary.
- Zabbix pack *ClusterForge zelf (HA)*: *VIP on two nodes (split-brain)* ignores ARP replies from the node's own interfaces and from the default gateway (proxy ARP). The MAC that answered is reported as `vip_app_dup_mac` / `vip_db_dup_mac`.
- The audit action of the automatic Zabbix proxy assignment was missing from the event catalog, so the timeline showed its raw name.

## [0.14.1] - 2026-12-20

### Security
- Database manager: a read-only session is now really read-only. Without Write, only reading statements run (SELECT, WITH, SHOW, EXPLAIN, ...); COPY, `INTO OUTFILE`/`DUMPFILE` and functions that write files or change the server (such as `lo_export`, `pg_terminate_backend`, `set_config`) are refused, also inside MariaDB's `/*! ... */`. Client commands of psql and mariadb (`\!`, `\copy ... program`, `system`, `source`, ...) are always refused, because they run shell commands on the node; mariadb also runs with `--binary-mode`. The server checks before it starts a query and the agent checks again (agent update recommended; older agents are still covered by the server check).
- Crash reporter: passwords and tokens in JSON (`"password":"..."`, also escaped inside a string), ClusterForge tokens (`cfa_`, `cfe_`, `cfi_`, `cfr_`) and PEM private keys are now scrubbed before an entry is stored.
- Templates no longer ship the addresses of one particular network as defaults: the LDAP outpost (`ldap_allow`) and the NPM admin UI (`admin_allow`) default to the cluster nodes only, Ollama and ntfy default to `ollama.home.arpa` / `ntfy.home.arpa`, and the firewall requirements follow the parameters (`urlhost`/`urlport`). Home Assistant gets a parameter `domotica_net` for its rule to the home-automation network. Migration 00258 stores the old default in every existing cluster that relied on it (and in the AI settings when the AI plugin was on without saved settings), so nothing changes on an existing installation. Examples in forms and error messages use neutral addresses.
- Web interface: development dependencies with known advisories (cross-spawn, zod, minimatch, semver via ESLint) are pinned to fixed versions; `pnpm audit` is clean.

### Fixed
- Authentik and Nginx Proxy Manager: leaving "LDAP outpost only from" or "Admin UI only from" empty (documented as "only the nodes themselves") failed to render the firewall script.
- `TestAgentUpgrades` failed since v0.13.0: it did not yet expect automatic agent updates to go to one node first.
- English interface: nine server messages from v0.14.0 (deploy diagnostics, the failover test via another data node, managed script repair, a reused CT number) were still Dutch.
- golangci-lint is clean again (unchecked errors, one capitalised error string).

### Changed
- This repository is now the source of ClusterForge. CI runs a leak scan (gitleaks over the full history, plus `scripts/lekscan.sh` for internal paths, private addresses and real domains), and Dependabot keeps dependencies up to date.
- Workflows, Makefile, deploy files and scripts have English comments and messages. `CF_TEST_WINDOW` defaults to `sun 03:00-05:00`, which is the same window as before.

## [0.14.0] - 2026-12-19

### Fixed
- Deploy wizard (new CTs, fully automatic): the suggested CT number could belong to an old node whose CT no longer exists (for example a node "Docker" still linked to 160). `pct create` worked, but linking the node failed on `nodes_proxmox_vm_key`, the inventory then linked the old node to the new CT, and the failed deploy showed "no CT or VM yet", so Clean up left the new CT behind. The suggestion now skips numbers that a node is still linked to; a number you choose yourself still works, and the deploy removes the old link first (logged in the step, event `node.proxmox_unlinked`). The same applies to VMs cloned from a template. A failed deploy now reads the CT or VM number from the step that created it when the node never got linked, so Clean up knows the guest.
- Zabbix: a helper script in `/usr/local/lib/clusterforge/` that came from an older template stayed on the node until someone ran Apply. On a node deployed in November, the old `zabbix-db.sh` checked table `config` (gone since Zabbix 7.4), failed thousands of times and even advised to delete the database. ClusterForge now updates these managed scripts itself: every 15 minutes it starts a normal Repair drift for the scripts in that folder that differ from the template (node by node, with the health gate), and nothing else. It tries the same difference at most once a day; if the repair fails, it stays on the Drift page. Event `drift.script_repair_requested`. The current template never advises deleting a database.
- Zabbix agent: Apply failed on Debian and Ubuntu derivatives such as Kali (`ID_LIKE=debian`) and PikaOS (`ID_LIKE=ubuntu`). The install script now also reads `ID_LIKE` and uses the repository of the base: the Debian version from `/etc/debian_version` (rolling releases such as kali-rolling get the newest stable, Debian 13), or the Ubuntu LTS from `UBUNTU_CODENAME` (24.04 when unknown). Nodes that failed before get a new attempt automatically because the script changed.
- Zabbix agent: automatic Apply no longer retries forever. After two failures in a row with the same settings it stops (the Zabbix page says so) until the settings, the key or the script change; Apply by hand always works. New columns in migration 00257.
- Failover test, scenario "stop a service" (nginx, haproxy): the test reported FAIL ("no other node took over") although the VIP moved to the other node within seconds. It waited for every VIP on the target node to move, including the own VIP of PostgreSQL that follows the primary and stays put when nginx stops. Stopping a service now only waits for the VIP of the test. Seen on VaultX and Homepage.
- Failover test on the VIP of a database (stop the database): the check before the test refused when the ClusterForge server could not reach the database port on the VIP, which is normal because the firewall only allows the database from the cluster nodes. When a write test runs via another data node, the test now starts and measures the interruption from those writes instead of from the server.
- Failover test: the default probe for VaultX was `/`, which VaultX redirects to https (301), so the check before the test refused. Templates can now name a probe path (`failover_probe`); VaultX uses `/health`. When a probe gets a redirect, the message says where it goes and suggests a path that does not redirect.
- Homepage: a new cluster without `npm_ip` never started. Node 1 failed every 15 seconds with "new cluster: creating key and settings": the step that writes `homepage.env` ended on the empty `npm_ip` test, so the file was never moved into place and nodes 2 and 3 kept waiting.
- Failover test: "VIP must return to the original node afterwards" could be turned on for a template with nopreempt (such as Homepage). The VIP then rightly stays on the other node and the test failed after 3 minutes with a misleading message about the service. Saving such a test is now refused with the reason.
- cssthema: a new cluster without a dashboard host or public CSS domain passed the deploy wizard, but node 1 then waited forever ("DASHBOARD_HOST is missing") and the deploy failed after 5 minutes on the VIP. Both are now required for a new cluster, like the trusted proxies.
- Deploy: when the checks at the end of a deploy fail (for example "no node has the VIP after 5 minutes"), the error now also shows the last error line of every app service that is not running on each node, such as "cf-cssthema-api: ERROR: new cluster: PUBLIC_BASE_URL is missing". Until now you only found that in the journal on the node.
- Media platform: a new deploy with new CTs always failed on "FUSE in the container" (`/dev/fuse` missing), because ClusterForge created the CTs without the FUSE feature. Templates can now ask for it (`fuse: true`) and the media platform does; the host agent then adds `fuse=1` to `pct create --features`. This needs agent protocol 71: with an older agent on the Proxmox host the deploy stops with a clear message to update the agents first.
- Media platform: a new cluster could never finish deploying. The deploy installs the software node after node, and node 1 ended with "SeaweedFS master answers", but the SeaweedFS masters only elect a leader once most of them run, so node 1 waited until it failed and nodes 2 and 3 never got their software. Template steps can now say `after_all: true`: a new deploy runs them in a step "Last steps on <node>" once every node has its software. The media platform uses it for that wait, which now also gives up after 3 minutes with a clearer message. Apply and Fix drift still run the step in its usual place.
- Agent replies to requests that took longer than 5 minutes (such as a long deploy step) were refused by NATS ("permissions violation for publish to _INBOX"), so the server reported "the agent did not answer in time" instead of the real error of the step. Agents may now answer for up to an hour.
- ClusterForge on its own cluster: a node that got the VIP without the server image (a failover after an update that only pulled on the VIP node, or a new node) never started the server. The image pull counted as "server not healthy", so after 3 checks keepalived took the VIP away and the standby branch stopped the server, which cancelled the pull, over and over. The pull now counts as start-up time (up to 15 minutes), and setting a new image on a standby (`set-image`) also pulls it in advance.
- ClusterForge on its own cluster: a normal Patroni switchover also moved the ClusterForge server to another node, because the write check failed for a few seconds and the node gave up the VIP after 3 checks. When the server itself still answers and only the database cannot write, the node now keeps the VIP for up to 45 seconds (another node would use the same database). A server that does not answer at all still loses the VIP within seconds.

### Added
- Health score, Platform card: "Node linked to a CT or VM that no longer exists", for nodes whose Proxmox number is not in a Proxmox link that was read without error in the last 10 minutes.

## [0.13.0] - 2026-12-19

### Fixed
- Patroni did not start after a reboot on nodes where the hardening step had run: it set `/etc/patroni/clusterforge.yml` to root:root 0640, while Patroni runs as `postgres` (PermissionError). The hardening step and the PostgreSQL/Patroni template now set root:postgres 0640, and the hardening check counts a Patroni config that postgres cannot read as work, so the next Apply repairs it. The agent also repairs it when it starts (also after a reboot or an agent update) and starts Patroni again if it had failed for that reason. Apply no longer flips the file between 0644 and 0640 (and reloads Patroni) on every run.
- Web interface: Next.js updated from 16.3.8 to 16.5.3, which closes the published Next.js advisories (two critical, one high). The interface is a static export served by the Go server, so these mainly affected the development server, but `pnpm audit` is clean again apart from one moderate advisory in a build-time dependency.
- `go test ./...` passes again on the public repository: the Grafana dashboard check is skipped when `docs/grafana-dashboard.json` is not there.
- Database reads: about 57 places did not check for an error after reading rows, so a database error mid-read silently gave an incomplete result (for example fewer peers or VIPs in the firewall input, or findings wrongly marked as resolved). They now handle it like a failed query.
- Settings → API and the generated runbook no longer point to internal documents (docs/grafana.md, docs/meldingen.md, docs/recepten-bijwerken.md) that are not in the repository.
- English interface: a few texts were still Dutch (ntfy placeholder, Proxmox firewall and certificate examples, the Ollama firewall hint, "now on" in failover, "logs and caches" in upkeep) and the maintenance window examples now use English day names (`daily`, `sat,sun`, `sun`), which the server already accepted. 66 more server messages (agent errors, template checks, the GitHub release lookup and three plugin descriptions) are translated.

- Snapshots of a container with a FUSE mount (such as the SeaweedFS mount of the media platform) no longer fail or hang. A snapshot freezes the container and a FUSE mount cannot freeze, so until now the agent refused such a snapshot. Before an update and before Apply, the agent now shuts the container down, takes the snapshot and starts it again (and always starts it again if the snapshot fails). Apply works one node at a time, so the cluster stays up. A snapshot you take by hand on a Proxmox page still refuses with the reason.
- Homepage update: the update no longer starts while the homepage on that node is already down. The update script checks `/api/healthz` first and stops with a clear message if the homepage does not answer; if it answers but reports itself unhealthy (for example a stuck worker), the update goes on and the new version only has to come back in the same state. If the new version does not come up after the database was already migrated, the script no longer restores the old code (which does not know the new schema and crash-loops): the new code stays, and the message names the database backup from before the update to restore if needed.
- Edit specification: a node whose agent is offline no longer only fails at Apply. The plan shows the offline nodes right away and lets you choose: start first (ClusterForge starts the Proxmox guest and waits for the agent) or skip and catch up later (Drift shows what is missing once the node is back; Repair drift catches it up). If every node with a change is off, the plan says so.
- Settings → About & updates showed the old image repository (`ghcr.io/jonasz1996/clusterforge-server`) and release link after the move to jbogaert-labs. The old address is now read as the new one, and a migration (00256) moves saved settings to `ghcr.io/jbogaert-labs/clusterforge-server` and `https://github.com/jbogaert-labs/clusterforge`. Your own fork is left alone.

### Added
- Settings → About & updates is now a full self-update page: the current and the newest version side by side, the changelog of every release since your version, the two sponsor buttons, a "Update safely" guide (for a ClusterForge cluster: all nodes on, snapshots of all nodes, update only from ClusterForge itself, never one node by hand) and the live output of the update job, which keeps following through the restart and offers a reload once the new version runs.
- Settings → Crash reporter: errors, panics and hard crashes of the server in one list, grouped with a counter. Panics in jobs, background loops and HTTP requests are captured with their stack; a fatal crash is written by the Go runtime to a file and shows up after the restart. Set it up (on/off, from error or warning, how many to keep, hide addresses), export a report as Markdown or JSON, and open the GitHub bug form with the version and the entry filled in. Passwords, tokens and keys are scrubbed before storing; nothing leaves the installation by itself. New table (migration 00255), `CF_CRASH_DIR` sets the folder for the crash file.
- A CI workflow on every pull request and push to `main`: gofmt, `go vet`, Go tests with the race detector, and for the web interface typecheck, lint, the translation check and a build.

### Changed
- Web interface v2, checked against the interface before v0.11.0: every menu destination, tab and page action is still there. Two things that had gone are back. On a platform page (Proxmox, Backup Server, TrueNAS, OPNsense, Docker) the platform name above the tabs is a menu again to jump to another platform in one click, like the old row of platforms. Nodes shows a header per cluster again, with the cluster link and its number of nodes, as the old tree did; the cluster filter shows the count per cluster too.
- Nodes and Clusters keep their filters in the address (`?zoek=`, `?cluster=`, `?lifecycle=`, `?omgeving=`, `?aandacht=1`), so a link, a reload or the back button shows the same list and a filtered list can be shared. With a filter on, the list says how many of the total it shows.
- Automatic agent updates go to one node first. As long as no connected agent runs the agent of the server yet (a new build, or a different signature after a repository move), ClusterForge updates one node, preferably outside production, and the rest only follows once that node is back with the new agent. A broken build can no longer reach every node in one night.
- Self-update in a ClusterForge cluster: Settings → About & updates lists the nodes of the cluster that are off. They do not get the new version now; the standby check aligns their image automatically once they are back.
- Tabs show the same counters as the menu, and the counters of the tabs behind "More ▾" add up on the More button, so an alert on such a tab (for example Proxmox → Wear) is visible without opening More.
- Nodes no longer has a Cluster column: the cluster headers (or the cluster filter) already say it.
## [0.12.0] - 2026-12-18

### Changed
- The app templates (VaultX, cssthema, homepage, media platform, Lokale AI, ModLab) now get their code and images from the jbogaert-labs organisation instead of the old personal repositories. The version defaults to `latest`: at the rollout ClusterForge looks up the newest release on GitHub (for example VaultX v0.9.3, Lokale AI 0.3.7, ModLab 1.6.0) and pins it in the cluster spec, so every node gets the same version and a cluster never changes version on its own. `latest` also works when you change a cluster or in a spec in Git. Without access to GitHub the rollout asks for a version instead.
- Existing clusters keep the version they run. A version that only exists in the old repository (an existing cluster or a takeover of an older install) is still fetched from there, without mixing up the tags of the two repositories.
- ClusterForge itself (template clusterforge and the self-update) uses `ghcr.io/jbogaert-labs/clusterforge-server`, also for release versions such as v0.11.0.

### Added
- A Language option (English or Dutch) when you roll out VaultX, cssthema, homepage, the media platform and ClusterForge: it sets the default language of the app and wins over the language of a taken-over install. Lokale AI gets the language of its installer. Left empty, the app keeps its own default.
- Template parameters can offer a fixed list of text values (shown as a drop-down) and can name the GitHub repository whose newest release `latest` becomes.
- Database manager (Databases → Database manager, plugin `databasebeheer`): an SQL console for the MariaDB Galera and PostgreSQL/Patroni databases of your clusters, like DBeaver. Pick a cluster and database, browse the schema (tables, views, columns, keys, estimated rows), write SQL with Ctrl+Enter (or run only the selection), keep a history, and download the result as CSV. The agents on the data nodes first agree on who runs the query (the Synced node with the VIP, or the Patroni primary), that agent runs it, and after a write the other nodes confirm the change reached them (Galera: the same transaction number; PostgreSQL: no replication lag). Every node has its own live log: the steps of its agent and the journal of MariaDB or Patroni. Reads can also run on one chosen node or on all nodes at once to compare. Sessions are read-only by default; writing is for administrators only, asks for the slug on a production cluster and is recorded in the audit log. Needs agent protocol 70 (update agents with the install script and `--upgrade`).

## [0.11.0] - 2026-12-18

### Fixed
- Dutch interface: every page first showed a flash of English text and logged a React hydration error (#418), because the static pages are built in English. Pages are now drawn in the browser, in the right language, and `<html lang>` is set before the first paint.

### Changed
- The menu moved from the sidebar to a top bar with drop-down menus, like the other jbogaert-labs apps: Overview, Infrastructure, Services, Maintenance and Security, with Settings behind the gear on the right. Infrastructure lists the platforms in use (Proxmox, Backup Server, TrueNAS, OPNsense, Docker) next to Clusters, Nodes and Map, so they are one click away. Pages get the full width (up to 7xl), which helps the wide tables. "Clusters & nodes" is now called "Infrastructure". On a narrow screen the menu is still a drawer. Every page, link, counter, "Show all" and Ctrl K work as before.
- Nodes is one table instead of a card per cluster, with tiles on top (nodes, healthy, attention, no agent), a cluster filter, "Only with attention" and an attention column that only shows what deviates (drift, an old or missing backup, a lifecycle other than active). Clusters gets the same tiles, filter and attention column. Every row has a ⋯ menu with the pages of that node or cluster (its tabs, logs, timeline, firewall, CrowdSec, vulnerabilities, event log), with the filter already filled in. `/nodes?cluster=<id>` shows the nodes of one cluster.
- One row of tabs per page instead of up to three. Proxmox (17 pages in three rows) is now one row: Datacenter, Guests, Per host, Storage, HA, Network, Host updates, with the rest (tasks, syslog, hardware, game mode, wear, ZFS, replication, Proxmox firewall, users and tokens, certificates) behind "More ▾". OPNsense, Docker and Backup Server work the same way. The tab that is open always stays in the row, every old address still works, and Ctrl K still finds every tab. A breadcrumb leads back to Platforms; the platforms themselves are in the Infrastructure menu.
- The README screenshots and demo GIF show the new layout.
- Vulnerabilities uses the same tabs as the rest: Packages, Hardening, Updates, Scans and Report in the row, Baseline, AI advice, Tools and Own scopes behind "More ▾". Its sub-pages now also show up in Ctrl K and in the browser tab title.
- The node page has a Security tab: drift, firewall, CrowdSec and the port scan of that node, which used to sit between the status cards and the network tab.

## [0.10.2] - 2026-12-17

### Fixed
- English interface: most plugin names and descriptions under Settings → Plugins were still Dutch (32 of 34); all of them are translated now, also in the on/off confirmations and the "needs" line.
- English interface: two Self-healing explanations for Galera (missing Galera scripts package, leftover `--wsrep-new-cluster` flag) and the runbook alarm "the new version does not start healthy" were too long for the extraction script and stayed Dutch. The script now also reads long and concatenated `Sprintf` formats.
- English interface: the collapse/expand buttons in the sidebar, the AI API curl example, the snapshot name placeholder and a comment in the generated homepage.dev config were Dutch.
- The "you manage this machine yourself" message for Proxmox hosts, PBS, OPNsense and TrueNAS no longer names a specific person.
- Release notes: the agent signing section is in English.

## [0.10.1] - 2026-12-16

### Fixed
- English interface: the last Dutch-only texts are translated. Dates and numbers follow the language (British format in English instead of always Belgian Dutch, also for decimals that had a fixed comma); about 400 texts that were still written directly in the code (titles and confirmations like "Restart X?", counts like "3 proposals", "5 min ago", badges, placeholders, Prometheus alert summaries) go through the translation files; about 1,050 more server messages (mostly agent errors, job output and protocol checks) are in the English catalog; `cf-agent -h` speaks English.
- English interface: the server catalog did not translate job logs (several lines at once) nor messages built in two steps (`%%s`), which left hundreds of messages Dutch even though their translation existed. It now translates job logs line by line and recognises those messages.
- English interface: SSH fixes waiting for confirmation (Vulnerabilities → Hardening), the rounds of Proxmox host updates and the apply history on the spec page did not show, and Kubernetes objects that are not ready kept their normal colour, because the code compared with the Dutch text the server already translated.
- The AI assistant and the local AI answer in the language of the question instead of always in Dutch; the AI scan writes in the installation's language.

## [0.10.0] - 2026-12-15

### Added
- One-line install and update: `curl -fsSL https://docs.jbogaert.be/clusterforge/install.sh | bash` (Linux) and `irm https://docs.jbogaert.be/clusterforge/install.ps1 | iex` (Windows with Docker Desktop). They check CPU, RAM and disk against the minimum requirements, offer to install Docker, download `compose.yaml`, create `.env` with random secrets (never overwritten, so the same line updates), back up the database before an update and offer to create the first admin account.
- `compose.yaml` in the repository root: the published images, without building. The image ships the same file for updates from the web interface.
- Documentation: `docs/` + `mkdocs.yml` in the root (site `https://docs.jbogaert.be/clusterforge/`), new page Security, Update renamed to Updating, minimum and recommended requirements in the README and on Installation, measured on a fresh install (core only and with everything); the installers check the core minimum (1 GB RAM, 10 GB disk; Windows 4 GB RAM).

### Fixed
- Fresh install: Settings (and Publish) no longer crash with a blank page. With no clusters or nodes yet, the publish overview sent `clusters`, `nodes` and `notices` as `null` instead of empty lists; the server now always sends lists and the web interface tolerates `null`.
- `install.sh` never stops silently: started with `sh` instead of `bash` it says so, any unexpected failure names the line and command, and inside an LXC container where Docker cannot start it points to the Proxmox options `nesting=1,keyctl=1`.
- Test install 14/12: the command line (`clusterforge-server admin create`, `user ...`, `db selfheal`) speaks English; `admin create` asks for the password also without a terminal and explains what to do when standard input is empty; the old Dutch flags (`-rol`, `-geldig`, `-gebruiker`, `aan|uit`) keep working next to `-role`, `-valid`, `-user`, `on|off`.
- An admin created with `admin create` must set up two-factor authentication at the first sign-in before it can do anything else.
- The sign-in page follows the installation's default language before you sign in (and sets `<html lang>`); the "session expired" notice and the return to the previous page work again in English.

- GitHub start page: new README (EN/NL) with logo, screenshots with demo data (overview, clusters, nodes, updates, backups), `.env.example` next to `compose.yaml`, documentation page Clusters & HA.
- Settings → About & updates: "Sponsor on GitHub" and "Buy me a coffee" buttons (a coffee link in the settings still wins).
- Plugins that are not stable yet carry the label **Experimental** (Kubernetes, Cloudflare, firewall requirements, config files, the AI plugins, ModLab, Local AI).

### Changed
- The release workflow runs when you publish a release on GitHub and no longer creates one itself; `deploy/install.sh` is replaced by the one-line installers.

### Fixed
- Web check 14/12 round 2 (template `nginx-proxy-manager`): TLS 1.2/1.3 with ECDHE ciphers only and `ssl_prefer_server_ciphers on` (NPM ships it off, the pentest flagged "cipher order not enforced"); the file replaces NPM's `ssl-ciphers.conf` through compose, so Apply restarts NPM once on the VIP node.
- Web check 14/12 round 2 (template `nginx-proxy-manager`): central security headers for every proxy host and NPM's own default/403/404 pages, each exactly once: `Strict-Transport-Security: max-age=31536000; includeSubDomains` (https only, no preload), `Permissions-Policy: camera=(), microphone=(), geolocation=()` and a `Content-Security-Policy-Report-Only` when the app sends none. An upstream that sends HSTS twice is collapsed to one, and NPM's per-host HSTS toggle no longer adds a second one. New parameters `security_headers`, `hsts`, `permissions_policy`, `permissions_allow` (hostname regex that keeps camera/mic, default media, rustdesk, remote, gaming, moonlight, Home Assistant) and `csp_report_only`. The block lives between markers in `/data/nginx/custom/http.conf`, checked with `nginx -t` and rolled back on error.
- Web check 14/12 round 2: the Publish scan reports a host whose response (through NPM, https) carries a security header more than once (`dubbele_header`), checked hourly from the NPM node; needs the agent update. The Authentik theme template no longer adds its own HSTS (NPM sets it centrally); apply the theme again to remove it from hosts that already have it.
- Web check 14/12 round 2: nginx on cluster nodes (Vault-X, cssthema, homepage, Zabbix, keepalived-nginx) gets TLS 1.2/1.3, ECDHE ciphers and `ssl_prefer_server_ciphers on` in `nginx.conf` (hardening step, `nginx -t` with rollback). A site that sets its own `ssl_*` (an app's TLS config) still wins.
- Web check 14/12 round 2 (plugin `cloudflare`): the zone's Minimum TLS Version is checked with the records; "Fix" sets it to 1.2 (needs Zone Settings: Edit on the token, otherwise a notice says what to do).
- Web check 14/12 round 2: ClusterForge's own UI sends HSTS, Permissions-Policy and Cross-Origin-Opener-Policy. The Let's Encrypt OCSP hosts are no longer allowed out from NPM (Let's Encrypt stopped OCSP in 2025).
- The login page and the Authentik re-confirm page are translated (English/Dutch).
- Web check 14/12: the Firewall page no longer hangs on "loading" (blocked traffic is summed once instead of per node; after 20 s a clear error with a retry button).
- Web check 14/12: "Apply firewall" no longer rolls back across whole clusters after an update. Only one automatic apply per cluster runs at a time, the check after applying skips a member that is applying itself and retries a missed probe three times, and the agent retries the new connection to the server three times.
- Web check 14/12: "Apply Zabbix agent" is no longer scheduled every hour on TrueNAS, OPNsense or FreeBSD agents (or after "managed cron jobs only run on Linux").
- Web check 14/12: the Zabbix trigger "DB-VIP …:5432 not reachable" (cssthema, homepage, Vault-X, media) is now measured from the cluster nodes (pg_isready via the DB-VIP) instead of by the Zabbix server, which the firewall rightly keeps away from 5432.
- Web check 14/12: a database server that is installed but stopped and disabled (Kali) no longer makes a node a database node.
- Web check 14/12: a forward proxy (squid, tinyproxy, privoxy) is no longer offered as a web service in Publish and Homepage apps.
- Web check 14/12: one HAProxy server that is down in many backends is one line on the Overview instead of one per backend.
- Web check 14/12 (plugin `centrale-meldingen`): an alarm without its own "resolved" message now gets a "Resolved" under the same problem ID after 6 hours without a repeat, so notification centres downstream close it too.
- A VIP stayed unreachable from other VLANs after a failover because the router kept the old MAC (incident 13/12). Every template keepalived.conf now repeats its gratuitous ARP every minute (`vrrp_garp_master_refresh 60`, repeat 2) and sends one more GARP once the stack is healthy (`cf-vip-garp.sh` notify script); `iputils-arping` is installed with keepalived.
- Pentest 13/12 round 3 (firewall per node): MariaDB 3306 on the `zabbix` and `home-assistant` templates only from the cluster nodes; the Zabbix agent port 10050 only from the Zabbix server and proxies (the addresses under Server of Zabbix agents plus the nodes of clusters with template `zabbix`, LAN when none are known); SMTP 25 on `postfix-relay` only from `mynetworks`, with a warning when it allows a /16 or wider. New firewall source `param:<name>` for template ports that follow a cluster parameter.
- Zabbix web interface: new parameters `web_url` (plain-http browsers are redirected to the HTTPS address behind Nginx Proxy Manager; the API and `/cf-health` stay reachable for ClusterForge) and `web_toegang` (ports 80/443 only from these networks; empty = LAN). `composer.json`, dotfiles and the `app`, `local` and `tests` folders are no longer served.
- Automatic updates no longer update the node that holds a VIP (or the database VIP), so the VIP and the database leader never move to a freshly updated node.

### Added
- Signed agents: every image carries `cf-agent.manifest` (version, protocol, sha256 per binary) with a minisign signature (secret `CF_AGENT_SIGNING_KEY`, tool `cf-release-sign`). `agent.sh` checks the sha256 and the signature (minisign or openssl 3) and installs a pinned version (`--version`, `--pubkey`); releases attach the signed agents and an `agent.sh` with key and version built in. The server checks the signature at startup and offers no agent updates when it fails (`CF_AGENT_PUBKEY` pins the key).
- Agent compatibility: the server refuses agents below protocol 23 (`CF_AGENT_MIN_PROTOCOL` can raise it) with "update agent": enrolling returns HTTP 426, a connected old agent gets no commands except the update. See the new docs page Agents.
- AI vulnerability check (plugin `ai-diagnose`): every night the local AI weighs the open vulnerabilities (apt, images, pip/npm in app folders via Trivy, pentest, network scan) — exploitable here, priority in five levels and a fix — under Vulnerabilities → AI advice, KEV and critical first, with a Fix button (rolling update per cluster with only the affected packages and a snapshot first; Proxmox hosts, PBS, OPNsense and TrueNAS get advice only). A notification per new critical finding goes to the ntfy channel `beveiliging`. The pentest can push its findings to `POST /api/v1/pentest/findings` with an API token with scope `pentest`.
- Plugin `ai-diagnose` (off by default, needs plugin `ai`): AI → Diagnosis reads the whole system (read-only) and reports findings in five levels (critical, high, medium, low, info), each with cause, impact and the exact command or diff. Every fix has a Yes/No button; after Yes ClusterForge runs it as a normal task with a snapshot first where possible. Guard rails for every AI action: never more than one cluster member at a time, never while other members are unhealthy or busy, never firewall, SSH, user or network changes, and a kill switch (also `CF_AI_KILL_SWITCH=1`). Optional cloud API (Anthropic) next to the local Ollama; the key is stored encrypted and only its last 4 characters are shown.
- Plugin `vip-bereik`: the server probes every VIP over TCP each minute; when it answers on its holder but not from outside, the holder sends a gratuitous ARP, and an alarm follows if that does not help. It also installs arping on all nodes of clusters with a VIP.

## [0.9.0] - unreleased

First public release. ClusterForge manages clusters of Proxmox containers and VMs (Keepalived, Patroni, Galera, Docker and more) from one web interface with a small agent on each node.

### Added
- Settings → About & updates (plugin `over-updates`): version, commit and build date, new releases with their notes, one-click update with backup, health check and automatic rollback, links to the documentation and an optional "buy me a coffee" link. Installations managed by ClusterForge show the exact steps instead of the button.
- Multilingual web interface (English and Dutch) with translation files, a language per user and a default language per installation.
- `install.sh` for a one-line installation and update with Docker Compose, and `clusterforge-server update-script`.
- Release workflow: semver tags, images for amd64 and arm64 on GHCR, GitHub Release with notes from this file.
- Documentation site (`website/`, English and Dutch), SECURITY.md, CONTRIBUTING.md and issue templates.
- Demo data and a Playwright script (`web/demo`) for screenshots and the demo GIF without a real environment.

### Fixed
- About & updates: the documentation, coffee and release links were never shown (only internal links were accepted).

### Legal
- Licensed under the GNU Affero General Public License v3.0 (`LICENSE`).

### Privacy
- No telemetry. The only outgoing call is the optional release check to the configured GitHub Releases URL.

## [0.5.0]

First tagged version (internal).
