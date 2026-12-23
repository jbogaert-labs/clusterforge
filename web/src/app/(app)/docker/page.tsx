"use client";

import Link from "next/link";
import { ago, formatBytes } from "@/components/inventory/bits";
import { Alert, Badge, Button, PageHeader } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { envLabel, findingLabel, groupHosts, hostReady, useDockerHosts, useRefreshDocker, type DockerFinding, type DockerHost } from "@/lib/docker";
import { tr } from "@/lib/tr";

function errText(e: unknown) {
  return e instanceof ApiError ? e.message : tr("common.er_ging_iets_mis");
}

// Docker → Overzicht: elke node met Docker, per cluster, met wat er draait,
// wat aandacht vraagt en hoeveel schijf Docker gebruikt.
export default function DockerOverview() {
  const q = useDockerHosts();
  const refresh = useRefreshDocker();
  const hosts = q.data?.hosts ?? [];
  const need = q.data?.protocol ?? 46;
  const groups = groupHosts(hosts);
  const t = hosts.reduce(
    (a, h) => {
      const s = h.summary;
      if (!s || hostReady(h, need)) return a;
      a.running += s.running;
      a.stopped += s.stopped + s.paused;
      a.problems += s.problems?.length ?? 0;
      a.images += s.images;
      a.disk += (s.disk?.images ?? 0) + (s.disk?.containers ?? 0) + (s.disk?.volumes ?? 0) + (s.disk?.build_cache ?? 0);
      a.reclaim += s.disk?.reclaimable ?? 0;
      return a;
    },
    { running: 0, stopped: 0, problems: 0, images: 0, disk: 0, reclaim: 0 },
  );
  const old = hosts.filter((h) => h.online && !h.supported).length;

  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("common.docker")}
        description={tr("p.docker.docker_op_elke_node_met")}
        actions={
          <Button variant="secondary" onClick={() => refresh.mutate()} disabled={refresh.isPending}>
            {refresh.isPending ? tr("p.docker.vernieuwen") : tr("common.vernieuwen")}
          </Button>
        }
      />
      {q.isError && <Alert>{errText(q.error)}</Alert>}
      {refresh.isError && <Alert>{errText(refresh.error)}</Alert>}
      {q.isLoading && <p className="text-sm text-slate-500">{tr("common.laden")}</p>}
      {q.data && hosts.length === 0 && (
        <Alert kind="info">
          {tr("p.docker.nog_geen_node_met_docker")}{" "}
          <Link href="/nodes" className="underline">
            {tr("p.docker.nodes_agent_installeren")}
          </Link>
          {tr("p.docker.clusterforge_herkent_docker_vanzelf")}
        </Alert>
      )}
      {old > 0 && (
        <Alert kind="info">
          {old === 1 ? tr("p.docker.een_agent_is") : tr("p.docker.agents_zijn", { old })} {tr("p.docker.te_oud_voor_docker_protocol", { need })}{" "}
          <Link href="/nodes" className="underline">
            {tr("common.nodes_agents_bijwerken")}
          </Link>
          .
        </Alert>
      )}
      {hosts.length > 0 && (
        <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-6">
          <Stat label={tr("common.nodes")} value={hosts.length} />
          <Stat label={tr("p.docker.draaiend")} value={t.running} />
          <Stat label={tr("common.gestopt")} value={t.stopped} />
          <Stat label={tr("p.docker.aandacht")} value={t.problems} tone={t.problems > 0 ? "red" : undefined} />
          <Stat label={tr("p.docker.images")} value={t.images} />
          <Stat
            label={tr("common.schijf_2")}
            value={formatBytes(t.disk)}
            sub={t.reclaim > 0 ? tr("p.docker.op_te_ruimen", { formatBytes: formatBytes(t.reclaim) }) : undefined}
          />
        </div>
      )}
      {groups.map((g) => (
        <section key={g.key || "los"} className="space-y-3">
          <h2 className="flex flex-wrap items-center gap-2 text-sm font-semibold tracking-wide text-slate-500 uppercase">
            {g.key ? (
              <Link href={`/clusters/detail?id=${g.key}`} className="hover:underline">
                {g.label}
              </Link>
            ) : (
              g.label
            )}
            {g.environment && <Badge tone={g.environment === "prod" ? "red" : "slate"}>{envLabel[g.environment] ?? g.environment}</Badge>}
            <span className="font-normal normal-case">
              · {g.hosts.length} {g.hosts.length === 1 ? "node" : tr("common.nodes_2")}
            </span>
          </h2>
          <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
            {g.hosts.map((h) => (
              <HostCard key={h.node_id} h={h} need={need} />
            ))}
          </div>
        </section>
      ))}
    </div>
  );
}

function Stat({ label, value, sub, tone }: { label: string; value: number | string; sub?: string; tone?: "red" }) {
  return (
    <div className="rounded-lg border border-slate-200 bg-white px-4 py-3 dark:border-slate-800 dark:bg-slate-900">
      <div className="text-xs text-slate-500">{label}</div>
      <div className={`text-xl font-semibold tabular-nums ${tone === "red" ? "text-red-600 dark:text-red-400" : ""}`}>{value}</div>
      {sub && <div className="text-xs text-slate-500">{sub}</div>}
    </div>
  );
}

function HostCard({ h, need }: { h: DockerHost; need: number }) {
  const why = hostReady(h, need);
  const s = h.summary;
  const disk = s?.disk;
  return (
    <div className="space-y-3 rounded-lg border border-slate-200 bg-white p-4 dark:border-slate-800 dark:bg-slate-900">
      <div className="flex flex-wrap items-center gap-2">
        <Link href={`/nodes/detail?id=${h.node_id}`} className="font-medium hover:underline">
          {h.hostname}
        </Link>
        {h.vip_holder && <Badge tone="blue">VIP</Badge>}
        {why ? <Badge tone="amber">{why}</Badge> : h.check_error ? <Badge tone="red">{tr("common.fout_2")}</Badge> : null}
        <span className="ml-auto text-xs text-slate-500">{tr("p.docker.docker", { version: s?.version || h.docker_version || "?" })}</span>
      </div>
      {h.check_error && !why && <p className="text-xs text-red-600 dark:text-red-400">{h.check_error}</p>}
      {s ? (
        <>
          <div className="flex flex-wrap gap-x-4 gap-y-1 text-sm">
            <span>
              <b className="tabular-nums">{s.running}</b> {tr("p.docker.draaiend_2")}
            </span>
            <span className="text-slate-500">
              <b className="tabular-nums">{s.stopped}</b> {tr("common.gestopt_2")}
            </span>
            {s.paused > 0 && (
              <span className="text-slate-500">
                <b className="tabular-nums">{s.paused}</b> {tr("p.docker.gepauzeerd")}
              </span>
            )}
            <span className="text-slate-500">
              <b className="tabular-nums">{s.images}</b> {tr("p.docker.images_2")}
            </span>
          </div>
          {disk && (
            <div className="text-xs text-slate-500">
              {tr("p.docker.schijf_images_volumes_containers", {
                formatBytes: formatBytes(disk.images),
                formatBytes2: formatBytes(disk.volumes),
                formatBytes3: formatBytes(disk.containers),
              })}
              {disk.build_cache > 0 && tr("p.docker.buildcache", { v: formatBytes(disk.build_cache) })}
              {disk.reclaimable > 0 && <> {tr("p.docker.op_te_ruimen_2", { formatBytes: formatBytes(disk.reclaimable) })}</>}
            </div>
          )}
          {(s.problems?.length ?? 0) > 0 && (
            <ul className="space-y-1 text-sm">
              {s.problems!.map((p) => (
                <li key={p.id} className="flex flex-wrap items-baseline gap-2">
                  <Badge tone={p.reason === "unhealthy" || p.reason === "herstartlus" ? "red" : "amber"}>{p.reason}</Badge>
                  <span className="font-mono text-xs break-all">{p.name}</span>
                  <span className="text-xs text-slate-500">{p.status}</span>
                </li>
              ))}
            </ul>
          )}
          {(s.findings?.length ?? 0) > 0 && <Findings h={h} list={s.findings!} />}
          {(s.warnings?.length ?? 0) > 0 && (
            <details className="text-xs text-amber-700 dark:text-amber-400">
              <summary className="cursor-pointer">{tr("p.docker.waarschuwing_en_van_docker", { count: s.warnings!.length })}</summary>
              <ul className="mt-1 list-disc pl-4">
                {s.warnings!.map((w) => (
                  <li key={w}>{w}</li>
                ))}
              </ul>
            </details>
          )}
          <div className="text-xs text-slate-500 dark:text-slate-400">
            {s.os}
            {s.cpus > 0 && ` · ${s.cpus} CPU · ${formatBytes(s.mem_total)} RAM`}
            {h.checked_at && tr("common.f.gelezen_suffix", { v: ago(h.checked_at) })}
          </div>
        </>
      ) : (
        !why && <p className="text-sm text-slate-500">{tr("p.docker.nog_niet_gelezen_dat_gebeurt")}</p>
      )}
    </div>
  );
}

// Findings toont de risico's per container; wat root op de host geeft,
// staat open.
function Findings({ h, list }: { h: DockerHost; list: DockerFinding[] }) {
  const serious = list.filter((f) => findingLabel[f.kind]?.serious);
  const kinds = Object.keys(findingLabel) as DockerFinding["kind"][];
  return (
    <details open={serious.length > 0} className="text-xs">
      <summary className="cursor-pointer text-slate-600 dark:text-slate-400">
        {tr("p.docker.beveiliging", { count: list.length })} {list.length === 1 ? tr("p.docker.bevinding") : tr("p.docker.bevindingen")}
        {serious.length > 0 && <span className="text-amber-700 dark:text-amber-400"> {tr("p.docker.root_op_de_host", { count: serious.length })}</span>}
      </summary>
      <ul className="mt-1 space-y-1">
        {kinds
          .map((k) => [k, list.filter((f) => f.kind === k)] as const)
          .filter(([, fs]) => fs.length > 0)
          .map(([k, fs]) => (
            <li key={k} title={findingLabel[k].hint}>
              <Badge tone={findingLabel[k].serious ? "amber" : "slate"}>{findingLabel[k].label}</Badge>{" "}
              {fs.map((f, i) => (
                <span key={f.id + i}>
                  {i > 0 && ", "}
                  <Link className="hover:underline" href={`/docker/container?node=${h.node_id}&id=${f.id}`}>
                    {f.name}
                  </Link>
                  {f.detail && k === "public-port" && <span className="text-slate-500"> ({f.detail})</span>}
                </span>
              ))}
            </li>
          ))}
      </ul>
    </details>
  );
}
