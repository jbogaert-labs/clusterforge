"use client";

import Link from "next/link";
import { formatBytes } from "@/components/inventory/bits";
import { Badge, Card } from "@/components/ui";
import {
  useClusterApps,
  type AppIssue,
  type AppStorage,
  type ClusterApp,
  type NodeAppStatus,
} from "@/lib/apps";
import { tr, fmtLocale } from "@/lib/tr";

const timeFmt = new Intl.DateTimeFormat(fmtLocale(), {
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
});

const replicationHelp: Record<string, string> = {
  "000": tr("c.apps.clusterapps.een_kopie"),
  "001": tr("c.apps.clusterapps.n2_kopieen_elk_volume_op"),
  "002": tr("c.apps.clusterapps.n3_kopieen_elk_volume_op"),
};

function Issues({ issues }: { issues: AppIssue[] }) {
  if (issues.length === 0) return null;
  return (
    <ul className="mb-4 space-y-2">
      {issues.map((i, n) => (
        <li
          key={n}
          className={
            i.tone === "red"
              ? "rounded-md bg-red-50 px-3 py-2 text-sm text-red-800 dark:bg-red-950 dark:text-red-200"
              : "rounded-md bg-amber-50 px-3 py-2 text-sm text-amber-900 dark:bg-amber-950 dark:text-amber-200"
          }
        >
          <div className="font-medium">{i.title}</div>
          {i.detail && <div className="mt-0.5 opacity-90">{i.detail}</div>}
        </li>
      ))}
    </ul>
  );
}

function roleBadge(n: NodeAppStatus) {
  if (n.stale) return <Badge tone="slate">{tr("c.apps.clusterapps.geen_recente_stand")}</Badge>;
  switch (n.role) {
    case "actief":
      return <Badge tone="green">{tr("c.apps.clusterapps.actief_vip")}</Badge>;
    case "stand-by":
      return <Badge tone="blue">{tr("c.apps.clusterapps.stand_by")}</Badge>;
    case "voor-overstap":
      return <Badge tone="amber">{tr("c.apps.clusterapps.voor_de_overstap")}</Badge>;
    default:
      return <Badge>{n.role || tr("common.onbekend_2")}</Badge>;
  }
}

function NodeColumn({ n }: { n: NodeAppStatus }) {
  const bad = n.checks.filter((c) => !c.ok);
  return (
    <div className="rounded-md border border-slate-200 p-3 dark:border-slate-800">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <Link
          href={`/nodes/detail?id=${n.node_id}`}
          className="font-medium text-brand-700 hover:underline dark:text-sky-300"
        >
          {n.hostname}
        </Link>
        {roleBadge(n)}
      </div>
      <div className="mt-1 text-xs text-slate-500 dark:text-slate-400">
        {tr("common.versie")}{" "}
        <span className="font-mono">
          {n.version ? n.version.slice(0, 12) : "?"}
        </span>
        {n.ref && n.ref !== n.version && <> ({n.ref})</>} {" "}{tr("c.apps.clusterapps.stand_van")}{" "}
        {timeFmt.format(new Date(n.updated_at))}
      </div>
      <ul className="mt-3 space-y-1 text-sm">
        {n.checks.map((c) => (
          <li key={c.id} className="flex items-start gap-2">
            <span
              aria-label={c.ok ? tr("c.apps.clusterapps.in_orde") : tr("c.apps.clusterapps.probleem")}
              className={
                c.ok
                  ? "mt-1.5 h-2 w-2 shrink-0 rounded-full bg-emerald-500"
                  : c.severity === "red"
                    ? "mt-1.5 h-2 w-2 shrink-0 rounded-full bg-red-500"
                    : "mt-1.5 h-2 w-2 shrink-0 rounded-full bg-amber-500"
              }
            />
            <span>
              {c.label}
              {!c.ok && c.detail && (
                <span className="block text-xs text-slate-500 dark:text-slate-400">
                  {c.detail}
                </span>
              )}
            </span>
          </li>
        ))}
      </ul>
      {n.values.length > 0 && (
        <dl className="mt-3 space-y-1 border-t border-slate-100 pt-2 text-xs dark:border-slate-800">
          {n.values.map((v) => (
            <div key={v.id} className="flex justify-between gap-3">
              <dt className="text-slate-500 dark:text-slate-400">{v.label}</dt>
              <dd className="text-right font-medium">{v.value}</dd>
            </div>
          ))}
        </dl>
      )}
      {bad.length === 0 && !n.stale && (
        <div className="mt-2 text-xs text-emerald-700 dark:text-emerald-400">
          {tr("c.apps.clusterapps.alle_controles_in_orde")}</div>
      )}
    </div>
  );
}

function StoragePanel({ s }: { s: AppStorage }) {
  const max = Math.max(
    1,
    ...s.nodes.map((n) => Math.max(n.disk_total, n.bytes)),
  );
  const reps = Object.entries(s.replications ?? {});
  return (
    <div className="mt-5">
      <h3 className="mb-2 text-sm font-semibold">{tr("c.apps.clusterapps.media_per_node_seaweedfs")}</h3>
      <Issues issues={s.issues} />
      {s.volume_count > 0 && (
        <p className="mb-3 text-sm text-slate-600 dark:text-slate-300">
          {tr("c.apps.clusterapps.volumes_samen_aan_media_elk", { volume_count: s.volume_count, formatBytes: formatBytes(s.logical_bytes) })}{reps.length > 0 && (
            <>
              {tr("c.apps.clusterapps.replicatie")}{" "}
              {reps
                .map(
                  ([r, n]) =>
                    `${r} (${replicationHelp[r] ?? r}${reps.length > 1 ? `, ${n} volumes` : ""})`,
                )
                .join(", ")}
            </>
          )}
          .{" "}
          {s.under_replicated === 0
            ? tr("c.apps.clusterapps.elk_volume_heeft_al_zijn")
            : tr("c.apps.clusterapps.volumes_hebben_te_weinig_kopieen", { under_replicated: s.under_replicated })}
          {s.leader && <> {" "}{tr("c.apps.clusterapps.leider", { leader: s.leader })}</>}
        </p>
      )}
      <ul className="space-y-2">
        {s.nodes.map((n) => {
          const used = n.disk_total > 0 ? n.disk_total - n.disk_free : 0;
          return (
            <li key={n.hostname}>
              <div className="flex flex-wrap justify-between gap-2 text-sm">
                <span className="font-medium">{n.hostname}</span>
                <span className="text-slate-600 dark:text-slate-300">
                  {tr("c.apps.clusterapps.media", { formatBytes: formatBytes(n.bytes) })}{n.disk_total > 0 && (
                    <>
                      {" "}
                      {tr("c.apps.clusterapps.vrij_van", { formatBytes: formatBytes(n.disk_free) })}{" "}
                      {formatBytes(n.disk_total)}
                    </>
                  )}
                </span>
              </div>
              <div
                className="relative mt-1 h-2.5 overflow-hidden rounded bg-slate-100 dark:bg-slate-800"
                role="img"
                aria-label={`${n.hostname}: ${formatBytes(n.bytes)} media`}
              >
                {n.disk_total > 0 && (
                  <div
                    className="absolute inset-y-0 left-0 bg-slate-300 dark:bg-slate-600"
                    style={{ width: `${(used / max) * 100}%` }}
                  />
                )}
                <div
                  className="absolute inset-y-0 left-0 bg-sky-600 dark:bg-sky-400"
                  style={{ width: `${(n.bytes / max) * 100}%` }}
                />
              </div>
            </li>
          );
        })}
      </ul>
      {reps.length === 1 && reps[0][0] === "001" && s.nodes.length >= 3 && (
        <p className="mt-2 text-xs text-slate-500 dark:text-slate-400">
          {tr("c.apps.clusterapps.met_001_staat_elk_volume")}</p>
      )}
    </div>
  );
}

function AppPanel({ a }: { a: ClusterApp }) {
  return (
    <div>
      <Issues issues={a.issues} />
      <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
        {a.nodes.map((n) => (
          <NodeColumn key={n.node_id} n={n} />
        ))}
      </div>
    </div>
  );
}

/** Kaart Applicatie (fase 29): de stand die de template per node meldt. */
export function ClusterAppsCard({ clusterId }: { clusterId: string }) {
  const q = useClusterApps(clusterId);
  const data = q.data;
  if (!data || (data.apps.length === 0 && !data.storage)) return null;
  const title =
    data.apps.length === 1 ? tr("c.apps.clusterapps.applicatie", { title: data.apps[0].title }) : tr("c.apps.clusterapps.applicatie_2");
  return (
    <div id="applicatie" className="scroll-mt-20">
      <Card title={title}>
        {data.apps.map((a) => (
          <AppPanel key={a.app} a={a} />
        ))}
        {data.storage && <StoragePanel s={data.storage} />}
        <p className="mt-4 text-xs text-slate-500 dark:text-slate-400">
          {tr("c.apps.clusterapps.elke_node_meldt_elke_minuut")}</p>
      </Card>
    </div>
  );
}
