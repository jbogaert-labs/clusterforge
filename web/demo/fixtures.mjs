// Demo-gegevens voor schermafbeeldingen en de demo-GIF.
// Volledig verzonnen: geen echte namen, adressen of hostnamen. Netwerk
// 10.42.0.0/16, domein example.com. De API-antwoorden volgen de schema's
// in api/openapi.yaml; wat hier ontbreekt, krijgt een lege lijst.

const now = Date.now();
const ago = (min) => new Date(now - min * 60_000).toISOString();
const id = (n) => `00000000-0000-4000-8000-${String(n).padStart(12, "0")}`;

const clusterDefs = [
  { slug: "web-prod", name: "Web (production)", type: "nginx", env: "prod", desc: "Public websites behind two Nginx nodes and a VIP", nodes: ["web-01", "web-02"], vip: "10.42.10.100", score: 96, grade: "A", tpl: "nginx" },
  { slug: "db-prod", name: "PostgreSQL (production)", type: "postgresql_ha", env: "prod", desc: "Patroni cluster with three nodes and a database VIP", nodes: ["pg-01", "pg-02", "pg-03"], vip: "10.42.20.100", score: 92, grade: "A", tpl: "postgresql-ha" },
  { slug: "galera-prod", name: "MariaDB Galera", type: "mariadb_ha", env: "prod", desc: "Galera cluster for the shop and the wiki", nodes: ["maria-01", "maria-02", "maria-03"], vip: "10.42.20.110", score: 78, grade: "C", status: "degraded", reason: "maria-03: replication lag 42 s", drift: 1, tpl: "mariadb-ha" },
  { slug: "docker-apps", name: "Docker apps", type: "docker", env: "test", desc: "Containers for internal tools", nodes: ["docker-01", "docker-02"], vip: "10.42.30.100", score: 88, grade: "B", tpl: "docker-hosts" },
  { slug: "cron", name: "Scheduled jobs", type: "cron", env: "prod", desc: "Backups, reports and cleanups, active on one node at a time", nodes: ["cron-01", "cron-02"], vip: "10.42.40.100", score: 100, grade: "A", tpl: "cron" },
  { slug: "monitoring-lab", name: "Monitoring (lab)", type: "generic", env: "lab", desc: "Grafana and Prometheus to try new dashboards", nodes: ["mon-01"], vip: "", score: 84, grade: "B", tpl: "generic-app" },
];

let nodeN = 100;
export const clusters = [];
export const nodes = [];
clusterDefs.forEach((c, ci) => {
  const cid = id(ci + 1);
  clusters.push({
    id: cid, slug: c.slug, name: c.name, description: c.desc, type: c.type, environment: c.env,
    status: c.status ?? "healthy", status_reason: c.reason ?? "", status_since: ago(60 * 24 * (ci + 2)),
    tags: [c.env, c.type], git_repo_url: c.env === "prod" ? "https://github.com/example/infra" : "", git_managed: c.env === "prod",
    template_name: c.tpl, template_version: "1.2.0", spec_revision: 7 + ci, applied_revision: 7 + ci,
    created_at: ago(60 * 24 * 90), updated_at: ago(30 + ci * 13),
    node_count: c.nodes.length, vip_count: c.vip ? 1 : 0,
    vips: c.vip ? [{ address: c.vip, owner_hostname: c.nodes[0] }] : [],
    drift: { status: c.drift ? "drift" : "in_sync", nodes_with_drift: c.drift ?? 0, checked_at: ago(4) },
    impact: "none", impacted_by: [], score: c.score, grade: c.grade,
  });
  c.nodes.forEach((h, ni) => {
    nodeN++;
    const subnet = 10 + ci * 10;
    const degraded = c.status === "degraded" && ni === c.nodes.length - 1;
    nodes.push({
      id: id(nodeN), hostname: h, role: ni === 0 && c.vip ? "primary" : "member", description: "",
      lifecycle: "active", primary_ip: `10.42.${subnet}.${11 + ni}`, tags: [c.env],
      cluster_id: cid, cluster_slug: c.slug, cluster_name: c.name,
      status: degraded ? "degraded" : "healthy", status_reason: degraded ? "replication lag 42 s" : "", status_since: ago(60 * 24 * 3),
      drift_status: c.drift && degraded ? "drift" : "in_sync",
      created_at: ago(60 * 24 * 90), updated_at: ago(2),
      agent: { id: id(nodeN + 500), version: "v0.9.0", commands: true, enrolled_at: ago(60 * 24 * 60), last_seen_at: ago(0.2), connection: "online" },
      proxmox: { connection_id: id(900), connection_name: "pve", vmid: 200 + nodeN, found: true, type: "lxc", host: `pve-0${(nodeN % 3) + 1}`, name: h, status: "running", uptime: 86400 * (5 + ni) },
    });
  });
});

const audit = [
  { m: 3, action: "cluster.applied", summary: "Template nginx 1.2.0 applied to Web (production), VIP owner last", cat: "jobs", who: "admin", cl: 0 },
  { m: 18, action: "failover.passed", summary: "Failover test on PostgreSQL (production): VIP moved in 2.4 s", cat: "failover", who: "system", cl: 1 },
  { m: 47, action: "backup.verified", summary: "Backup of pg-02 restored in a sandbox and verified", cat: "backups", who: "system", cl: 1 },
  { m: 95, action: "drift.detected", summary: "Drift on maria-03: /etc/mysql/conf.d/galera.cnf differs from the template", cat: "drift", who: "system", cl: 2 },
  { m: 180, action: "node.updated", summary: "docker-02: 14 packages updated, no reboot needed", cat: "jobs", who: "system", cl: 3 },
  { m: 300, action: "user.login", summary: "admin logged in with two-factor authentication", cat: "security", who: "admin", cl: null },
].map((e, i) => ({
  id: 1000 - i, ts: ago(e.m), action: e.action, category: e.cat, summary: e.summary,
  actor: e.who === "system" ? { type: "system", id: "", name: "system" } : { type: "user", id: id(1), name: "admin" },
  on_behalf_of: null, subject: { type: "cluster", id: e.cl == null ? "" : clusters[e.cl].id, name: e.cl == null ? "" : clusters[e.cl].name, deleted: false },
  cluster: e.cl == null ? null : { id: clusters[e.cl].id, slug: clusters[e.cl].slug, name: clusters[e.cl].name },
  node: null, job: null, ip: "10.42.90.20", session: "", changes: [], payload: {},
}));

const attention = {
  items: [
    { id: "lag-maria-03", tone: "amber", title: "maria-03 lags behind the cluster", detail: "Galera replication is 42 seconds behind. ClusterForge keeps watching; it heals by itself in most cases.", href: "/clusters/detail?id=" + clusters[2].id, count: 1, since: ago(25), impact: "service_ok", actions: [] },
    { id: "drift-galera", tone: "amber", title: "1 node differs from its template", detail: "maria-03: galera.cnf was changed outside ClusterForge.", href: "/clusters/detail?id=" + clusters[2].id, count: 1, since: ago(95), impact: "service_ok", actions: [] },
  ],
  badges: { "/clusters": { count: 1, tone: "amber" } },
};

const plugins = {
  plugins: [
    { key: "over-updates", name: "About & updates", description: "Version, releases, one-click update.", enabled: true, default: true, requires: [], containers: [], web: ["/instellingen/over"] },
    { key: "crowdsec", name: "CrowdSec", description: "CrowdSec on the nodes.", enabled: true, default: true, requires: [], containers: [], web: ["/crowdsec"] },
  ],
};

const about = {
  build: { version: "v0.9.0", commit: "3f9c2ab71d0e", build_date: ago(60 * 24 * 2), image: "ghcr.io/example/clusterforge-server:v0.9.0" },
  settings: { release_url: "https://github.com/example/clusterforge", image_repo: "", docs_url: "https://example.github.io/clusterforge/", coffee_url: "https://buymeacoffee.com/example", prereleases: false, updated_at: ago(600) },
  mode: "compose", managed: false,
  releases: [
    { tag: "v0.9.1", name: "v0.9.1", notes: "### Fixed\n- Failover test waits for the VIP before measuring\n- Translations for the node list\n\n### Changed\n- Faster drift checks on large clusters", url: "https://github.com/example/clusterforge/releases/tag/v0.9.1", published_at: ago(60 * 5), prerelease: false, branch: "main", newer: true },
    { tag: "v0.9.0", name: "v0.9.0", notes: "First public release.", url: "https://github.com/example/clusterforge/releases/tag/v0.9.0", published_at: ago(60 * 24 * 2), prerelease: false, branch: "main", newer: false },
  ],
  update: true, checked_at: ago(12), can_update: true, target_image: "ghcr.io/example/clusterforge-server:v0.9.1",
};
about.latest = about.releases[0];

// Antwoorden per "METHODE /pad"; een functie krijgt de URL.
const agentUpgrades = {
  version: "v0.9.0", protocol: 67, archs: ["amd64", "arm64"], auto: true, prod_auto: false, night_only: true,
  prod_halted: false, halted_by: "", prod_queue: [], off_cluster_ids: [], running: [],
  agents: nodes.map((n) => ({
    node_id: n.id, hostname: n.hostname, cluster_id: n.cluster_id, cluster_name: n.cluster_name, cluster_slug: n.cluster_slug,
    cluster_environment: clusters.find((c) => c.id === n.cluster_id)?.environment ?? "", version: "v0.9.0", protocol: 67,
    arch: "amd64", online: true, state: "current", why: "", auto: true,
  })),
};


// Updates (pakketten per node) en back-ups (Proxmox) voor de schermafbeeldingen.
const pkgSets = [
  ["openssl", "libssl3", "curl"], ["nginx", "nginx-common"], ["postgresql-16", "libpq5"], [], ["docker-ce", "containerd.io"], ["tzdata"],
];
export const updates = {
  run_protocol: 20, smart_protocol: 40,
  nodes: nodes.map((n, i) => {
    const c = clusters.find((x) => x.id === n.cluster_id);
    const pk = pkgSets[i % pkgSets.length];
    return {
      pve_host: false, node_id: n.id, hostname: n.hostname, cluster_id: n.cluster_id, cluster_name: n.cluster_name, cluster_slug: n.cluster_slug,
      cluster_environment: c?.environment ?? "", online: true, protocol: 67, supported: true, smart: true,
      upgrades_total: pk.length, upgrades_security: pk.includes("openssl") || pk.includes("nginx") ? pk.length : 0, packages: pk,
      reboot_required: i === 4, apt_updated_at: ago(35 + i), docker_version: c?.type === "docker" ? "27.5.1" : "",
      compose_projects: [], docker_reports: [], has_database: ["postgresql_ha", "mariadb_ha"].includes(c?.type ?? ""),
      vip_holder: n.role === "primary", facts_at: ago(3),
    };
  }),
};
const backupConn = id(900);
export const backups = {
  items: nodes.map((n, i) => {
    const stale = n.hostname === "mon-01";
    const t = ago(stale ? 60 * 60 : 60 * (3 + (i % 5)));
    return {
      connection_id: backupConn, connection_name: "pve", vmid: n.proxmox.vmid, name: n.hostname, label: "", guest_type: "lxc",
      node: { id: n.id, name: n.hostname }, cluster: { id: n.cluster_id, name: n.cluster_name }, watched: false,
      freshness: stale ? "stale" : "ok", reason: stale ? "Newest backup is 60 hours old (max 36 h)" : "", since: stale ? ago(60 * 24) : null,
      max_age_hours: 36,
      latest: { volid: `pbs:backup/ct/${n.proxmox.vmid}/${t}`, storage: "pbs", host: n.proxmox.host, time: t, size: (2 + (i % 4)) * 1024 ** 3, format: "pbs-ct", notes: "", protected: false, verify: "ok" },
      count: 14,
      last_verification: i % 3 === 0 ? { run_id: id(700 + i), result: "pass", summary: "Restored in a sandbox, services started, database answered", finished_at: ago(60 * 20 + i), recovery_seconds: 40 + i * 3 } : null,
    };
  }),
  connections: [{ id: backupConn, name: "pve", checked_at: ago(6), error: "", watch: [], not_backed_up: [], backup_count: nodes.length * 14 }],
  clusters: clusters.map((c) => ({ id: c.id, freshness: c.slug === "monitoring-lab" ? "stale" : "ok" })),
  sandboxes: [],
};

export const routes = {
  "GET /api/v1/agent-upgrades": agentUpgrades,
  "GET /api/v1/health": { status: "ok", version: "v0.9.0", database: "ok", metrics: "ok", nats: "ok" },
  "GET /api/v1/clusters": { items: clusters },
  "GET /api/v1/nodes": { items: nodes },
  "GET /api/v1/attention": attention,
  "GET /api/v1/plugins": plugins,
  "GET /api/v1/nav/usage": { kubernetes: false, gitops: true, dependencies: true, proxmox: true, docker: true, pbs: false, truenas: false, opnsense: false, zabbix: false, aiverslag: false },
  "GET /api/v1/audit": { items: audit, next_before: 0 },
  "GET /api/v1/backups": backups,
  "GET /api/v1/updates": updates,
  "GET /api/v1/service-down": { items: [] },
  "GET /api/v1/auto-brakes": { items: [] },
  "GET /api/v1/auto-changes": { items: [] },
  "GET /api/v1/about": about,
  "GET /api/v1/locale": { default_locale: "en", available: ["en", "nl"] },
  "GET /api/v1/agent-endpoints": { server_url: "https://clusterforge.example.com", server_source: "setting", nats_url: "tls://clusterforge.example.com:4222", nats_source: "setting", server_setting: "", nats_setting: "", server_default: "", nats_default: "", protocol: 67, agents: [], running: [] },
};

export function me(locale) {
  return {
    user: { id: id(1), username: "admin", role: "admin", totp_enabled: true, created_at: ago(60 * 24 * 90), kube_learning: false, must_change_password: false, must_setup_totp: false },
    csrf_token: "demo", session_expires_at: new Date(now + 3600_000).toISOString(), auth_method: "password", mfa: true, authentik_linked: false,
    locale, default_locale: "en",
  };
}
