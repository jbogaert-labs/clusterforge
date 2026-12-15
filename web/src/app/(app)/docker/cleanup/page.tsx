"use client";

import { Suspense, useState, type ReactNode } from "react";
import { errText, inScope, NodeSections, rowsFrom, ScopeBar, useDockerAll, useDockerRun, useScope } from "@/components/docker/common";
import { formatBytes } from "@/components/inventory/bits";
import { Alert, Button, PageHeader } from "@/components/ui";
import { composeProject, containerName, cpath, shortId, useDockerHosts, type ContainerSummary, type DockerCall, type DockerHost, type SystemDF } from "@/lib/docker";
import { useIsAdmin } from "@/lib/inventory";
import { tr } from "@/lib/tr";

export default function Page() {
  return (
    <Suspense>
      <Cleanup />
    </Suspense>
  );
}

type Item = { label: string; size?: number };
type Part = { key: string; title: string; hint: string; items: Item[]; size: number; calls: DockerCall[]; what: string };
type Row = { host: DockerHost; parts: Part[] };

// parts zegt per soort wat weg kan, met de lijst vooraf. Gestopte containers
// van stacks die ClusterForge beheert, blijven staan: die horen bij Stacks.
function partsOf(host: DockerHost, df: SystemDF, containers: ContainerSummary[]): Part[] {
  const managed = new Set((host.stacks ?? []).map((s) => s.name));
  const sizeRw = new Map((df.Containers ?? []).map((c) => [c.Id, c.SizeRw ?? 0]));
  const stopped = containers.filter((c) => (c.State === "exited" || c.State === "created" || c.State === "dead") && !managed.has(composeProject(c)));
  const usedImages = new Set(containers.map((c) => c.ImageID));
  const images = (df.Images ?? []).filter((im) => !usedImages.has(im.Id));
  const volumes = (df.Volumes ?? []).filter((v) => v.UsageData && v.UsageData.RefCount === 0);
  const cache = (df.BuildCache ?? []).filter((b) => !b.InUse);
  const sum = (xs: (number | undefined)[]) => xs.reduce<number>((a, b) => a + Math.max(0, b ?? 0), 0);
  return [
    {
      key: "containers",
      title: tr("p.docker.cleanup.gestopte_containers"),
      hint: tr("p.docker.cleanup.niet_van_een_beheerde_stack"),
      items: stopped.map((c) => ({ label: `${containerName(c)} (${c.Status})`, size: sizeRw.get(c.Id) })),
      size: sum(stopped.map((c) => sizeRw.get(c.Id))),
      calls: stopped.map((c) => ({ method: "DELETE", path: cpath(c.Id) })),
      what: tr("p.docker.cleanup.gestopte_container_s_van_verwijderen", { count: stopped.length, hostname: host.hostname }),
    },
    {
      key: "images",
      title: tr("p.docker.cleanup.images_zonder_container"),
      hint: tr("p.docker.cleanup.ook_images_met_een_tag"),
      items: images.map((im) => ({ label: im.RepoTags?.find((t) => t !== "<none>:<none>") ?? tr("p.docker.cleanup.geen_tag", { v: shortId(im.Id) }), size: im.Size })),
      size: sum(images.map((im) => im.Size)),
      calls: [{ method: "POST", path: "/images/prune", query: { filters: JSON.stringify({ dangling: ["false"] }) } }],
      what: tr("p.docker.cleanup.alle_images_die_geen_container", { hostname: host.hostname }),
    },
    {
      key: "volumes",
      title: tr("p.docker.cleanup.ongebruikte_volumes"),
      hint: tr("p.docker.cleanup.de_gegevens_erin_zijn_daarna"),
      items: volumes.map((v) => ({ label: v.Name, size: v.UsageData?.Size })),
      size: sum(volumes.map((v) => v.UsageData?.Size)),
      calls: [{ method: "POST", path: "/volumes/prune", query: { filters: JSON.stringify({ all: ["true"] }) } }],
      what: tr("p.docker.cleanup.alle_volumes_die_geen_container", { hostname: host.hostname }),
    },
    {
      key: "build",
      title: tr("p.docker.cleanup.buildcache"),
      hint: tr("p.docker.cleanup.alleen_wat_nu_niet_in"),
      items: cache.length ? [{ label: tr("p.docker.cleanup.n_cache", { count: cache.length }) }] : [],
      size: sum(cache.map((b) => b.Size)),
      calls: [{ method: "POST", path: "/build/prune" }],
      what: tr("p.docker.cleanup.de_buildcache_van_leegmaken", { hostname: host.hostname }),
    },
  ];
}

function Cleanup() {
  const isAdmin = useIsAdmin();
  const hostsQ = useDockerHosts();
  const dfQ = useDockerAll<SystemDF>("/system/df", undefined, 60_000);
  const containersQ = useDockerAll<ContainerSummary[]>("/containers/json", { all: "1" }, 30_000);
  const [scope, setScope] = useScope();
  const [search, setSearch] = useState("");
  const { run, modal } = useDockerRun();
  const need = hostsQ.data?.protocol ?? 46;
  const hosts = (hostsQ.data?.hosts ?? []).filter((h) => inScope(h, scope) && (!search.trim() || h.hostname.toLowerCase().includes(search.trim().toLowerCase())));
  const containersBy = new Map((containersQ.data ?? []).map((r) => [r.node_id, r.data ?? []]));
  const { rows, errors } = rowsFrom<SystemDF, Row>(dfQ.data, hosts, (h, df) => [{ host: h, parts: partsOf(h, df, containersBy.get(h.node_id) ?? []) }]);
  const total = rows.reduce((a, r) => a + r.parts.reduce((b, p) => b + p.size, 0), 0);

  return (
    <div className="space-y-5">
      <PageHeader
        title={tr("common.opruimen")}
        description={tr("p.docker.cleanup.wat_er_op_elke_node")}
      />
      <ScopeBar hosts={hostsQ.data?.hosts ?? []} scope={scope} setScope={setScope} search={search} setSearch={setSearch}>
        {rows.length > 0 && <span className="text-sm text-slate-600 dark:text-slate-400">{tr("p.docker.cleanup.samen_vrij_te_maken_ongeveer", { formatBytes: formatBytes(total) })}</span>}
      </ScopeBar>
      {(dfQ.isError || containersQ.isError) && <Alert>{errText(dfQ.error ?? containersQ.error)}</Alert>}
      {dfQ.isLoading && <p className="text-sm text-slate-500">{tr("common.laden")}</p>}
      <NodeSections hosts={hosts} rows={rows} errors={errors} need={need} filtered={false}>
        {(h, rs) => (
          <div className="grid gap-3 p-3 md:grid-cols-2">
            {(rs[0]?.parts ?? []).map((p) => (
              <PartCard key={p.key} part={p}>
                {isAdmin && p.items.length > 0 && (
                  <Button variant="secondary-danger" onClick={() => void run(h.node_id, h.hostname, p.calls, { title: tr("common.f.opruimen", { name: p.title }), what: p.what })}>
                    {tr("common.opruimen")}</Button>
                )}
              </PartCard>
            ))}
          </div>
        )}
      </NodeSections>
      {modal}
    </div>
  );
}

function PartCard({ part, children }: { part: Part; children: ReactNode }) {
  const [open, setOpen] = useState(false);
  const shown = open ? part.items : part.items.slice(0, 5);
  return (
    <div className="rounded-md border border-slate-200 p-3 dark:border-slate-800">
      <div className="flex items-start gap-2">
        <div className="min-w-0 flex-1">
          <div className="text-sm font-medium">
            {part.title}{" "}
            <span className="font-normal text-slate-500 tabular-nums">
              {part.items.length ? `${part.key === "build" ? "" : part.items.length + " · "}${formatBytes(part.size)}` : tr("common.niets")}
            </span>
          </div>
          <p className="text-xs text-slate-500">{part.hint}</p>
        </div>
        {children}
      </div>
      {part.items.length > 0 && part.key !== "build" && (
        <ul className="mt-2 space-y-0.5 font-mono text-xs break-all">
          {shown.map((it) => (
            <li key={it.label} className="flex gap-2">
              <span className="min-w-0 flex-1">{it.label}</span>
              {it.size !== undefined && <span className="text-slate-500 tabular-nums">{formatBytes(it.size)}</span>}
            </li>
          ))}
          {part.items.length > 5 && (
            <li>
              <button type="button" className="font-sans text-brand-600 hover:underline" onClick={() => setOpen(!open)}>
                {open ? tr("p.docker.cleanup.minder") : tr("p.docker.cleanup.nog", { v: part.items.length - 5 })}
              </button>
            </li>
          )}
        </ul>
      )}
    </div>
  );
}
