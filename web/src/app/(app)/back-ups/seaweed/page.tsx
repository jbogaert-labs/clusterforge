"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import Link from "next/link";
import { useState } from "react";
import {
  Empty,
  QueryState,
  tableClass,
  tdClass,
  thClass,
} from "@/components/inventory/bits";
import { Alert, Badge, Button, Card, PageHeader } from "@/components/ui";
import type { components } from "@/lib/api/schema";
import { useIsAdmin } from "@/lib/inventory";
import { call } from "@/lib/replace";
import { tr, fmtLocale } from "@/lib/tr";

// Plugin seaweed-controle (Jonas 8/12): 32 bestanden in het media-SeaweedFS
// misten chunks op alle kopieën. Elke week een read-only volume.fsck per
// cluster en elke 5 min het journal van weed mount. Volgt
// internal/seaweedcheck; ClusterForge wist of herstelt nooit zelf iets.

type View = components["schemas"]["SeaweedCheckView"];
type Cluster = components["schemas"]["SeaweedCheckCluster"];
type Run = components["schemas"]["SeaweedFsckRun"];

const timeFmt = new Intl.DateTimeFormat(fmtLocale(), {
  weekday: "short",
  day: "numeric",
  month: "short",
  hour: "2-digit",
  minute: "2-digit",
});

const days = [
  "zondag",
  "maandag",
  "dinsdag",
  "woensdag",
  "donderdag",
  "vrijdag",
  "zaterdag",
];

const triggerLabel: Record<Run["trigger"], string> = {
  schedule: tr("p.back_ups.seaweed.wekelijks"),
  manual: tr("p.back_ups.seaweed.met_de_hand"),
  mount_restart: tr("p.back_ups.seaweed.na_harde_herstart_van_de"),
};

function StateBadge({ r }: { r: Run }) {
  switch (r.state) {
    case "running":
      return <Badge tone="blue">{tr("p.back_ups.seaweed.loopt")}</Badge>;
    case "clean":
      return <Badge tone="green">{tr("p.back_ups.seaweed.in_orde")}</Badge>;
    case "failed":
      return <Badge tone="amber">{tr("common.mislukt")}</Badge>;
    default:
      return r.lost > 0 ? (
        <Badge tone="red">{tr("p.back_ups.seaweed.kapot", { lost: r.lost })}</Badge>
      ) : (
        <Badge tone="amber">{tr("p.back_ups.seaweed.onvolledig", { partial: r.partial })}</Badge>
      );
  }
}

function Files({ runId }: { runId: string }) {
  const q = useQuery({
    queryKey: ["seaweed-check", "run", runId],
    queryFn: () => call<Run>("GET", `/seaweed-check/runs/${runId}`),
  });
  const r = q.data;
  return (
    <QueryState q={q}>
      {r && r.files.length === 0 ? (
        <Empty>{tr("p.back_ups.seaweed.geen_bestanden_met_ontbrekende_chunks")}</Empty>
      ) : (
        r && (
          <div className="relative -mx-4 overflow-x-auto sm:mx-0">
            <table className={tableClass}>
              <thead>
                <tr>
                  <th className={thClass}>{tr("p.back_ups.seaweed.bestand_pad_in_de_filer")}</th>
                  <th className={thClass}>{tr("p.back_ups.seaweed.kopieen")}</th>
                  <th className={thClass}>{tr("p.back_ups.seaweed.volumes")}</th>
                  <th className={thClass}>{tr("p.back_ups.seaweed.ontbreekt_op")}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {r.files.map((f) => (
                  <tr key={f.path}>
                    <td className={`${tdClass} font-mono text-xs break-all`}>
                      {f.path}
                    </td>
                    <td className={tdClass}>
                      {f.all_copies ? (
                        <Badge tone="red">{tr("p.back_ups.seaweed.alle_kopieen")}</Badge>
                      ) : (
                        <Badge tone="amber">{tr("p.back_ups.seaweed.deel")}</Badge>
                      )}
                      {f.volume_gone && (
                        <span className="block text-xs text-slate-500">
                          {tr("p.back_ups.seaweed.volume_bestaat_niet_meer")}</span>
                      )}
                    </td>
                    <td className={`${tdClass} text-xs`}>
                      {f.volumes.join(", ")}
                    </td>
                    <td className={`${tdClass} text-xs`}>
                      {f.nodes.join(", ")}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
            {r.lost + r.partial > r.files.length && (
              <p className="mt-2 text-xs text-slate-500">
                {tr("p.back_ups.seaweed.alleen_de_eerste_van", { count: r.files.length, v: r.lost + r.partial })}{" "}
                {tr("p.back_ups.seaweed.bestanden_staan_hier")}</p>
            )}
          </div>
        )
      )}
      {r?.error && <Alert kind="error">{r.error}</Alert>}
      {r?.output && (
        <details className="mt-3">
          <summary className="cursor-pointer text-xs text-slate-500">
            {tr("p.back_ups.seaweed.uitvoer_van_weed_zonder_de")}</summary>
          <pre className="mt-2 max-h-80 overflow-auto rounded bg-slate-50 p-2 text-xs dark:bg-slate-950">
            {r.output}
          </pre>
        </details>
      )}
    </QueryState>
  );
}

function ClusterCard({
  c,
  isAdmin,
  onMsg,
}: {
  c: Cluster;
  isAdmin: boolean;
  onMsg: (m: string) => void;
}) {
  const qc = useQueryClient();
  const [open, setOpen] = useState<string | null>(c.last?.id ?? null);
  const run = useMutation({
    mutationFn: () =>
      call<{ id: string }>(
        "POST",
        `/seaweed-check/clusters/${c.cluster_id}/fsck`,
      ),
    onSuccess: () => {
      onMsg(
        tr("p.back_ups.seaweed.de_controle_loopt_read_only", { name: c.name }),
      );
      void qc.invalidateQueries({ queryKey: ["seaweed-check"] });
    },
    onError: (e) => onMsg(String(e)),
  });
  return (
    <Card
      title={
        <span className="flex flex-wrap items-center gap-2">
          {c.name}
          {c.running && <Badge tone="blue">{tr("p.back_ups.seaweed.controle_loopt")}</Badge>}
          {c.last && <StateBadge r={c.last} />}
        </span>
      }
    >
      <div className="space-y-4">
        {c.notices.map((n) => (
          <Alert key={n.text} kind={n.level === "crit" ? "error" : "info"}>
            {n.text}
          </Alert>
        ))}
        <div className="flex flex-wrap items-center gap-3 text-sm text-slate-600 dark:text-slate-300">
          <span>
            {tr("p.back_ups.seaweed.controle_op")}{" "}{c.fsck_node || tr("p.back_ups.seaweed.geen_node_met_een_master")} {" "}{tr("p.back_ups.seaweed.volgende")}{" "}{timeFmt.format(new Date(c.next_run))}
          </span>
          {c.versions.length > 0 && (
            <span>{tr("p.back_ups.seaweed.seaweedfs", { versions: c.versions.join(", ") })}</span>
          )}
          {isAdmin && (
            <Button
              variant="secondary"
              disabled={c.running || run.isPending}
              onClick={() => run.mutate()}
            >
              {tr("common.nu_controleren")}</Button>
          )}
        </div>

        <div className="relative -mx-4 overflow-x-auto sm:mx-0">
          <table className={tableClass}>
            <thead>
              <tr>
                <th className={thClass}>{tr("common.node")}</th>
                <th className={thClass}>{tr("p.back_ups.seaweed.rollen")}</th>
                <th className={thClass}>{tr("p.back_ups.seaweed.weed_mount")}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
              {c.nodes.map((n) => (
                <tr key={n.node_id}>
                  <td className={tdClass}>
                    <Link
                      href={`/nodes/detail?id=${n.node_id}`}
                      className="hover:underline"
                    >
                      {n.hostname}
                    </Link>
                    <span className="block text-xs text-slate-500">
                      {n.version || tr("p.back_ups.seaweed.versie_onbekend")}
                      {n.leader && tr("p.back_ups.seaweed.leider_suffix")}
                      {!n.online && " · offline"}
                    </span>
                  </td>
                  <td className={`${tdClass} text-xs`}>{n.roles.join(", ")}</td>
                  <td className={tdClass}>
                    {!n.mount ? (
                      <span className="text-slate-500 dark:text-slate-400">{tr("common.geen_2")}</span>
                    ) : !n.mount.measure ? (
                      <span className="text-xs text-slate-500 dark:text-slate-400">
                        {n.mount.error || tr("p.back_ups.seaweed.nog_niet_gemeten")}
                      </span>
                    ) : (
                      <>
                        {n.mount.storm ? (
                          <Badge tone="red">{tr("p.back_ups.seaweed.n404_storm")}</Badge>
                        ) : n.mount.measure.lines > 0 ? (
                          <Badge tone="amber">
                            {tr("p.back_ups.seaweed.keer_404", { lines: n.mount.measure.lines })}</Badge>
                        ) : (
                          <Badge tone="green">{tr("p.back_ups.seaweed.geen_404")}</Badge>
                        )}
                        <span className="block text-xs text-slate-500">
                          {tr("p.back_ups.seaweed.harde_herstarts", { unit: n.mount.unit, restarts: n.mount.measure.restarts })}{n.mount.measure.result &&
                          n.mount.measure.result !== "success"
                            ? tr("p.back_ups.seaweed.laatste", { v: n.mount.measure.result })
                            : ""}
                        </span>
                        {n.mount.measure.top.length > 0 && (
                          <span className="block font-mono text-xs text-slate-500">
                            {n.mount.measure.top
                              .map((t) => `${t.fid} (${t.count}x)`)
                              .join(", ")}
                          </span>
                        )}
                      </>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>

        {c.runs.length > 0 && (
          <div>
            <h3 className="mb-2 text-sm font-semibold">{tr("p.back_ups.seaweed.controles")}</h3>
            <ul className="space-y-1 text-sm">
              {c.runs.map((r) => (
                <li key={r.id} className="flex flex-wrap items-center gap-2">
                  <StateBadge r={r} />
                  <span>{timeFmt.format(new Date(r.started_at))}</span>
                  <span className="text-xs text-slate-500">
                    {triggerLabel[r.trigger]} · {r.hostname}
                  </span>
                  {r.state !== "running" && (
                    <button
                      type="button"
                      className="text-xs text-brand-700 underline dark:text-sky-300"
                      onClick={() => setOpen(open === r.id ? null : r.id)}
                    >
                      {open === r.id ? tr("p.back_ups.seaweed.verbergen") : tr("common.bestanden_2")}
                    </button>
                  )}
                </li>
              ))}
            </ul>
          </div>
        )}
        {open && <Files runId={open} />}
      </div>
    </Card>
  );
}

export default function SeaweedCheckPage() {
  const isAdmin = useIsAdmin();
  const [msg, setMsg] = useState("");
  const q = useQuery({
    queryKey: ["seaweed-check"],
    queryFn: () => call<View>("GET", "/seaweed-check"),
    refetchInterval: 60_000,
  });
  const v = q.data;
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.back_ups.seaweed.seaweedfs_controle")}
        description={
          v
            ? tr("p.back_ups.seaweed.elke_om_00_zoekt_clusterforge", { v: days[v.weekday], hour: v.hour, storm_lines: v.storm_lines, storm_window_min: v.storm_window_min })
            : undefined
        }
      />
      {msg && <Alert kind="info">{msg}</Alert>}
      <QueryState q={q}>
        {!v || v.clusters.length === 0 ? (
          <Card>
            <Empty>{tr("p.back_ups.seaweed.geen_nodes_met_seaweedfs")}</Empty>
          </Card>
        ) : (
          v.clusters.map((c) => (
            <ClusterCard
              key={c.cluster_id}
              c={c}
              isAdmin={isAdmin}
              onMsg={setMsg}
            />
          ))
        )}
      </QueryState>
    </div>
  );
}
