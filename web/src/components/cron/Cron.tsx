"use client";

import Link from "next/link";
import { useState } from "react";
import { ago, Empty, EnvBadge, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { ProdConfirm, prodConfirmed, useProdTotp } from "@/components/ProdConfirm";
import { Alert, Badge, Button, Card } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import {
  missingOn,
  useCronLogging,
  warningTone,
  resultInfo,
  sourceLabel,
  toggleable,
  useCronjobs,
  useToggleCron,
  worstResult,
  type CronGroup,
  type CronJob,
  type CronJobNode,
  type CronNodeRead,
} from "@/lib/cronjobs";
import { tr, fmtLocale } from "@/lib/tr";

const timeFmt = new Intl.DateTimeFormat(fmtLocale(), { weekday: "short", day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" });

// until zegt hoe lang het nog duurt tot iso, zoals "over 3 u".
export function until(iso: string | null | undefined, now = Date.now()) {
  if (!iso) return "";
  const s = Math.round((new Date(iso).getTime() - now) / 1000);
  if (s < 60) return tr("c.cron.zo_meteen");
  if (s < 3600) return tr("c.cron.cron.over_min", { Math: Math.floor(s / 60) });
  if (s < 86400) return tr("c.cron.cron.over_u", { Math: Math.floor(s / 3600) });
  return tr("c.cron.cron.over_d", { Math: Math.floor(s / 86400) });
}

function duration(n: CronJobNode) {
  if (!n.last_run || !n.last_end) return null;
  const s = Math.max(0, Math.round((new Date(n.last_end).getTime() - new Date(n.last_run).getTime()) / 1000));
  if (s < 60) return `${s} s`;
  if (s < 3600) return `${Math.floor(s / 60)} min ${s % 60} s`;
  return `${Math.floor(s / 3600)} u ${Math.floor((s % 3600) / 60)} min`;
}

export function ResultBadge({ n }: { n: CronJobNode }) {
  const r = resultInfo[n.last_result];
  const exit = n.last_exit !== null && n.last_result === "failed" ? ` (${n.last_exit})` : "";
  return (
    <Badge tone={r.tone}>
      {r.label}
      {exit}
    </Badge>
  );
}

function NodeRuns({ job, single }: { job: CronJob; single: boolean }) {
  return (
    <ul className="space-y-1">
      {job.nodes.map((n) => (
        <li key={n.node_id} className="flex flex-wrap items-center gap-x-2 gap-y-1">
          {!single && <span className="font-medium">{n.hostname}</span>}
          {!n.enabled ? (
            <Badge>{tr("common.uit_2")}</Badge>
          ) : (
            <>
              <ResultBadge n={n} />
              {n.missed_at && (
                <span title={tr("c.cron.cron.run_gemist_hint", { timeFmt: timeFmt.format(new Date(n.missed_at)) })}>
                  <Badge tone="amber">{tr("c.cron.cron.run_gemist")}</Badge>
                </span>
              )}
              {n.last_run && (
                <span className="text-xs text-slate-500" title={timeFmt.format(new Date(n.last_run))}>
                  {ago(n.last_run)}
                  {duration(n) && <>{tr("c.cron.cron.duurde")}{" "}{duration(n)}</>}
                </span>
              )}
              {n.failures > 0 && (
                <span className="text-xs text-red-700 dark:text-red-300">
                  {tr("c.cron.cron.van_mislukt_in_24_u", { failures: n.failures, runs: n.runs })}</span>
              )}
            </>
          )}
        </li>
      ))}
    </ul>
  );
}

// JobRows toont de jobs als tabel. Met group erbij zegt de kolom Nodes ook
// waar de job ontbreekt.
export function JobTable({ jobs, group, single, owner }: { jobs: CronJob[]; group?: CronGroup; single?: boolean; owner?: CronGroup }) {
  const isAdmin = useIsAdmin();
  const actions = isAdmin && !!owner;
  return (
    <div className="overflow-x-auto">
      <table className={tableClass}>
        <thead className="border-b border-slate-200 dark:border-slate-800">
          <tr>
            <th className={thClass}>{tr("common.wanneer")}</th>
            <th className={thClass}>{tr("common.commando")}</th>
            <th className={thClass}>{tr("common.gebruiker")}</th>
            <th className={thClass}>{single ? tr("c.cron.cron.laatste_run") : tr("c.cron.cron.nodes_en_laatste_run")}</th>
            <th className={thClass}>{tr("common.volgende")}</th>
            {actions && <th className={thClass} />}
          </tr>
        </thead>
        <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
          {jobs.map((j) => {
            const missing = group ? missingOn(j, group) : [];
            return (
              <tr key={j.key}>
                <td className={tdClass}>
                  <div>{j.describe || <span className="font-mono text-xs">{j.schedule}</span>}</div>
                  {j.describe && <div className="font-mono text-xs text-slate-500">{j.schedule}</div>}
                </td>
                <td className={`${tdClass} max-w-xl`}>
                  <div className="font-mono text-xs break-all">{j.command}</div>
                  {j.warnings.map((w) => (
                    <div
                      key={w.kind}
                      className={
                        w.level === "danger"
                          ? "mt-1 rounded-sm bg-red-50 px-2 py-1 text-xs text-red-800 dark:bg-red-950 dark:text-red-200"
                          : w.level === "warning"
                            ? "mt-1 rounded-sm bg-amber-50 px-2 py-1 text-xs text-amber-800 dark:bg-amber-950 dark:text-amber-200"
                            : "mt-1 text-xs text-slate-600 dark:text-slate-400"
                      }
                    >
                      <Badge tone={warningTone[w.level]}>{w.level === "danger" ? tr("c.cron.cron.gevaarlijk") : w.level === "warning" ? tr("c.cron.cron.let_op") : tr("c.cron.cron.tip")}</Badge>{" "}
                      {w.text}
                    </div>
                  ))}
                  <div className="mt-1 flex flex-wrap gap-1 text-xs text-slate-500">
                    <span title={j.line ? j.file + tr("common.f.komma_regel", { n: j.line }) : j.file}>
                      {j.source === "timer" ? j.file : `${sourceLabel[j.source]} · ${j.file}`}
                    </span>
                    {j.description && <span>· {j.description}</span>}
                    {j.package && <Badge>{tr("c.cron.cron.pakket", { package: j.package })}</Badge>}
                    {j.clusterforge && <Badge tone="blue">{tr("c.cron.cron.clusterforge")}</Badge>}
                  </div>
                </td>
                <td className={tdClass}>{j.user}</td>
                <td className={tdClass}>
                  <NodeRuns job={j} single={!!single} />
                  {missing.length > 0 && (
                    <div className="mt-1 text-xs text-amber-700 dark:text-amber-300">{tr("c.cron.cron.niet_op", { missing: missing.join(", ") })}</div>
                  )}
                  {j.differs.length > 0 && (
                    <div className="mt-1 text-xs text-amber-700 dark:text-amber-300">
                      {tr("c.cron.cron.anders_op")}<ul className="mt-0.5 space-y-0.5">
                        {j.differs.map((d, i) => (
                          <li key={i}>
                            <span className="font-medium">{d.hostname}</span>{" "}
                            {d.schedule !== j.schedule && <span className="font-mono">{d.schedule}</span>}
                            {d.command !== j.command && <span className="font-mono break-all"> {d.command}</span>}
                          </li>
                        ))}
                      </ul>
                    </div>
                  )}
                </td>
                <td className={`${tdClass} whitespace-nowrap`}>
                  {j.next_run ? (
                    <span title={timeFmt.format(new Date(j.next_run))}>{until(j.next_run)}</span>
                  ) : (
                    <span className="text-slate-500 dark:text-slate-400">–</span>
                  )}
                </td>
                {actions && owner && (
                  <td className={tdClass}>
                    <FoundActions j={j} g={owner} />
                  </td>
                )}
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

// FoundActions zijn de knoppen bij een gevonden job: overnemen in
// ClusterForge, en uit- of weer aanzetten op de nodes waar hij staat.
function FoundActions({ j, g }: { j: CronJob; g: CronGroup }) {
  const toggle = useToggleCron();
  const totp = useProdTotp();
  const [asking, setAsking] = useState<boolean | null>(null);
  const [confirm, setConfirm] = useState("");
  if (!toggleable(j)) return null;
  const prod = g.cluster_environment === "prod";
  const on = j.nodes.filter((n) => n.enabled);
  const off = j.nodes.filter((n) => !n.enabled);
  const run = (enabled: boolean) =>
    toggle.mutate(
      { key: j.key, nodes: enabled ? off : on, enabled, confirm: prod ? confirm : undefined },
      { onSuccess: () => setAsking(null) },
    );
  if (asking !== null) {
    return (
      <div className="w-64 space-y-2">
        <p className="text-sm">
          {asking
            ? tr("c.cron.cron.de_regel_staat_weer_aan", { off: off.map((n) => n.hostname).join(", ") })
            : tr("c.cron.cron.de_regel_komt_in_commentaar", { on: on.map((n) => n.hostname).join(", ") })}
        </p>
        {prod && <ProdConfirm slug={g.cluster_slug} value={confirm} onChange={setConfirm} />}
        <div className="flex gap-2">
          <Button disabled={toggle.isPending || (prod && !prodConfirmed(g.cluster_slug, confirm, totp))} onClick={() => run(asking)}>
            {toggle.isPending ? tr("common.bezig_3") : asking ? tr("c.cron.cron.aanzetten") : tr("c.cron.cron.uitzetten")}
          </Button>
          <Button variant="ghost" onClick={() => setAsking(null)}>
            {tr("common.annuleren")}</Button>
        </div>
        {toggle.isError && <Alert>{toggle.error.message}</Alert>}
      </div>
    );
  }
  return (
    <div className="flex flex-col items-start gap-1 text-sm whitespace-nowrap">
      {g.cluster_id && on.length > 0 && (
        <Link
          href={`/cronjobs/bewerken?cluster=${g.cluster_id}&overnemen=${encodeURIComponent(j.key)}`}
          className="text-brand-700 hover:underline dark:text-sky-300"
        >
          {tr("c.cron.cron.overnemen_in_clusterforge")}</Link>
      )}
      {on.length > 0 && (
        <button type="button" className="text-slate-600 hover:underline dark:text-slate-300" onClick={() => setAsking(false)}>
          {tr("c.cron.cron.uitzetten")}</button>
      )}
      {off.length > 0 && (
        <button type="button" className="text-slate-600 hover:underline dark:text-slate-300" onClick={() => setAsking(true)}>
          {tr("common.weer_aanzetten")}</button>
      )}
    </div>
  );
}

// LoggingHint zegt op welke nodes cron niet logt of een job lukte, met een
// knop om dat aan te zetten.
function LoggingHint({ nodes }: { nodes: CronNodeRead[] }) {
  const isAdmin = useIsAdmin();
  const logging = useCronLogging();
  const [done, setDone] = useState<string[]>([]);
  const off = nodes.filter((n) => n.error === "" && n.daemon === "cron" && !n.logging);
  if (off.length === 0 && done.length === 0) return null;
  const enable = async () => {
    const out: string[] = [];
    for (const n of off) {
      try {
        await logging.mutateAsync({ nodeId: n.node_id, enabled: true });
        out.push(tr("c.cron.aangezet", { name: n.hostname }));
      } catch (e) {
        out.push(`${n.hostname}: ${e instanceof Error ? e.message : tr("common.mislukt")}`);
      }
    }
    setDone(out);
  };
  return (
    <div className="mb-3 text-sm text-slate-600 dark:text-slate-400">
      {off.length > 0 && (
        <p>
          {tr("c.cron.cron.cron_logt_op_alleen_de", { off: off.map((n) => n.hostname).join(", ") })}</p>
      )}
      {isAdmin && off.length > 0 && (
        <div className="mt-2 flex flex-wrap items-center gap-2">
          <Button variant="secondary" disabled={logging.isPending} onClick={() => void enable()}>
            {logging.isPending ? tr("common.bezig_3") : tr("c.cron.cron.fouten_van_cron_vastleggen")}
          </Button>
          <span className="text-xs text-slate-500">
            {tr("c.cron.cron.zet_l_15_in_een")}</span>
        </div>
      )}
      {done.length > 0 && (
        <ul className="mt-2 text-xs">
          {done.map((d) => (
            <li key={d}>{d}</li>
          ))}
        </ul>
      )}
    </div>
  );
}

export function GroupCard({ g, showSystem }: { g: CronGroup; showSystem: boolean }) {
  const jobs = g.jobs.filter((j) => showSystem || j.package === "");
  const hidden = g.jobs.length - jobs.length;
  const failing = jobs.filter((j) => worstResult(j) === "failed").length;
  const missed = jobs.filter((j) => j.nodes.some((n) => n.enabled && n.missed_at)).length;
  const errors = g.nodes.filter((n) => n.error !== "");
  const title = (
    <span className="flex flex-wrap items-center gap-2">
      {g.cluster_id ? (
        <Link href={`/clusters/detail?id=${g.cluster_id}`} className="text-brand-700 hover:underline dark:text-sky-300">
          {g.cluster_name}
        </Link>
      ) : (
        <span>{tr("c.cron.cron.nodes_zonder_cluster")}</span>
      )}
      {g.cluster_environment && <EnvBadge env={g.cluster_environment} />}
      <span className="text-sm font-normal text-slate-500">
        {jobs.length} {jobs.length === 1 ? tr("c.cron.cron.job") : tr("c.cron.cron.jobs")} {" "}{tr("c.cron.cron.op", { v: g.nodes.map((n) => n.hostname).join(", ") })}</span>
      {failing > 0 && <Badge tone="red">{tr("c.cron.cron.mislukt", { failing })}</Badge>}
      {missed > 0 && <Badge tone="amber">{tr("c.cron.cron.gemist", { missed })}</Badge>}
      {jobs.some((j) => j.warnings.some((w) => w.level === "danger")) && <Badge tone="red">{tr("c.cron.cron.gevaarlijke_cronjob")}</Badge>}
      {jobs.some((j) => j.differs.length > 0) && <Badge tone="amber">{tr("c.cron.cron.verschilt_per_node")}</Badge>}
    </span>
  );
  return (
    <Card title={title}>
      {errors.map((n) => (
        <p key={n.node_id} className="mb-2 text-sm text-amber-700 dark:text-amber-300">
          {n.hostname}: {n.error}
          {n.ok_at && <span className="text-slate-500"> {" "}{tr("c.cron.cron.laatst_gelezen", { ago: ago(n.ok_at) })}</span>}
        </p>
      ))}
      <LoggingHint nodes={g.nodes} />
      {jobs.length === 0 ? (
        <p className="text-sm text-slate-500">{tr("c.cron.cron.geen_eigen_cronjobs_op_deze")}</p>
      ) : (
        <JobTable jobs={jobs} group={g} owner={g} />
      )}
      {hidden > 0 && (
        <p className="mt-2 text-xs text-slate-500">
          {hidden} {hidden === 1 ? tr("c.cron.cron.job") : tr("c.cron.cron.jobs")} {" "}{tr("c.cron.cron.van_debian_pakketten_verborgen")}</p>
      )}
    </Card>
  );
}

// NodeCronCard toont de cronjobs van één node, op de pagina van de node.
export function NodeCronCard({ nodeId }: { nodeId: string }) {
  const q = useCronjobs();
  const [showSystem, setShowSystem] = useState(false);
  const group = q.data?.find((g) => g.nodes.some((n) => n.node_id === nodeId));
  const read = group?.nodes.find((n) => n.node_id === nodeId);
  const all = (group?.jobs ?? [])
    .filter((j) => j.nodes.some((n) => n.node_id === nodeId))
    .map((j) => ({ ...j, nodes: j.nodes.filter((n) => n.node_id === nodeId) }));
  const jobs = all.filter((j) => showSystem || j.package === "");
  return (
    <Card
      title={
        <span className="flex flex-wrap items-center gap-2">
          {tr("c.cron.cron.cronjobs")}<Link href="/cronjobs" className="text-sm font-normal text-brand-700 hover:underline dark:text-sky-300">
            {tr("c.cron.cron.alle_cronjobs")}</Link>
        </span>
      }
    >
      <QueryState q={q}>
        {!read ? (
          <p className="text-sm text-slate-500">{tr("c.cron.cron.clusterforge_heeft_de_cronjobs_van")}</p>
        ) : (
          <>
            {read.error && <p className="mb-2 text-sm text-amber-700 dark:text-amber-300">{read.error}</p>}
            <LoggingHint nodes={[read]} />
            {jobs.length === 0 ? <Empty>{tr("c.cron.cron.geen_eigen_cronjobs_of_timers")}</Empty> : <JobTable jobs={jobs} single owner={group} />}
            {all.length > jobs.length && (
              <button type="button" className="mt-2 text-xs text-brand-700 hover:underline dark:text-sky-300" onClick={() => setShowSystem(true)}>
                {tr("c.cron.cron.ook_de_jobs_van_debian", { v: all.length - jobs.length })}</button>
            )}
          </>
        )}
      </QueryState>
    </Card>
  );
}
