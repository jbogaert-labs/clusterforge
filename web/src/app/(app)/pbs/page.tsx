"use client";

import Link from "next/link";
import { Suspense } from "react";
import { Empty, formatBytes, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { PbsGate, when } from "@/components/pbs/bits";
import { LinkCard } from "@/components/pbs/LinkCard";
import { PbsTaskTable } from "@/components/pbs/Tasks";
import { Meter, uptime } from "@/components/pve/bits";
import { Tile as Win, TileGrid } from "@/components/Tiles";
import { Alert, Badge, Card, cx, PageHeader } from "@/components/ui";
import { jobKindLabel, pct, usePbsOverview, type PbsDatastoreUsage, type PbsOverview, type PbsServer } from "@/lib/pbs";
import { tr } from "@/lib/tr";

export default function PbsPage() {
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.pbs.backup_server")}
        description={tr("p.pbs.je_proxmox_backup_server_in")}
      />
      <Suspense>
        <PbsGate>{(s) => <OverviewView key={s.node_id} srv={s} />}</PbsGate>
      </Suspense>
    </div>
  );
}

function OverviewView({ srv }: { srv: PbsServer }) {
  const o = usePbsOverview(srv.node_id);
  return (
    <QueryState q={o}>
      {o.data && (
        <div className="space-y-6">
          <Strip o={o.data} />
          {o.data.warnings.length > 0 && (
            <Card title={tr("common.aandacht_nodig")}>
              <ul className="space-y-1.5 text-sm">
                {o.data.warnings.map((w) => (
                  <li key={w.text} className="flex items-start gap-2">
                    <Badge tone={w.level === "crit" ? "red" : "amber"}>{w.level === "crit" ? tr("common.ernstig") : tr("common.let_op")}</Badge>
                    <span>{w.text}</span>
                  </li>
                ))}
              </ul>
            </Card>
          )}
          <TileGrid>
            <Win wide>
              <DatastoresCard o={o.data} />
            </Win>
            <Win>
              <MachineCard o={o.data} />
            </Win>
            <Win wide>
              <JobsCard o={o.data} />
            </Win>
            <Win>
              <Card title={tr("p.pbs.mislukt_24_u", { v: o.data.failed.length ? ` · ${o.data.failed.length}` : "" })}>
                {o.data.failed.length === 0 ? (
                  <p className="text-sm text-slate-500">{tr("p.pbs.geen_mislukte_taken_in_het")}</p>
                ) : (
                  <PbsTaskTable id={srv.node_id} tasks={o.data.failed} compact />
                )}
                <p className="mt-3 text-sm">
                  <Link href={`/pbs/taken?pbs=${srv.node_id}`} className="underline">
                    {tr("p.pbs.alle_taken")}</Link>
                </p>
              </Card>
            </Win>
            <Win>
              <LinkCard srv={srv} fingerprint={o.data.status?.info.fingerprint} />
            </Win>
          </TileGrid>
          {o.data.errors.length > 0 && <p className="text-xs text-slate-500">{tr("p.pbs.niet_gelezen", { errors: o.data.errors.join(" · ") })}</p>}
        </div>
      )}
    </QueryState>
  );
}

function Stat({ label, value, sub, tone }: { label: string; value: string; sub?: string; tone?: "red" | "amber" | "green" }) {
  return (
    <div className="rounded-lg border border-slate-200 bg-white p-3 dark:border-slate-800 dark:bg-slate-900">
      <div className="text-xs font-medium tracking-wide text-slate-500 uppercase">{label}</div>
      <div
        className={cx(
          "mt-1 text-xl font-semibold tabular-nums",
          tone === "red" && "text-red-600 dark:text-red-400",
          tone === "amber" && "text-amber-600 dark:text-amber-400",
          tone === "green" && "text-emerald-600 dark:text-emerald-400",
        )}
      >
        {value}
      </div>
      {sub && <div className="mt-0.5 truncate text-xs text-slate-500">{sub}</div>}
    </div>
  );
}

function Strip({ o }: { o: PbsOverview }) {
  const used = o.datastores.reduce((a, d) => a + (d.used || 0), 0);
  const total = o.datastores.reduce((a, d) => a + (d.total || 0), 0);
  const crit = o.warnings.filter((w) => w.level === "crit").length;
  const badJobs = o.jobs.filter((j) => !j.disable && j["last-run-state"] && j["last-run-state"] !== "OK" && !j["last-run-state"].startsWith("WARNINGS")).length;
  return (
    <div className="grid grid-cols-2 gap-3 md:grid-cols-3 xl:grid-cols-6">
      <Stat label={tr("common.server")} value={o.server.hostname} sub={`PBS ${o.version ?? o.server.version ?? "?"}`} />
      <Stat label={tr("p.pbs.datastores")} value={String(o.datastores.length)} sub={total ? tr("common.van_3", { formatBytes: formatBytes(used), formatBytes2: formatBytes(total) }) : undefined} />
      <Stat label={tr("common.gebruik")} value={`${Math.round(pct(used, total))}%`} tone={pct(used, total) >= 95 ? "red" : pct(used, total) >= 85 ? "amber" : undefined} sub={tr("p.pbs.alle_datastores_samen")} />
      <Stat label={tr("p.pbs.jobs")} value={String(o.jobs.length)} sub={badJobs ? tr("p.pbs.mislukt", { badJobs }) : tr("p.pbs.alles_ok")} tone={badJobs ? "red" : undefined} />
      <Stat label={tr("common.taken")} value={String(o.running)} sub={tr("p.pbs.lopen_nu_mislukt_24_u", { count: o.failed.length })} tone={o.failed.length ? "red" : undefined} />
      <Stat
        label={tr("p.pbs.aandacht")}
        value={o.warnings.length === 0 ? tr("p.pbs.niets") : String(o.warnings.length)}
        sub={crit > 0 ? tr("common.f.n_ernstig", { count: crit }) : o.warnings.length > 0 ? tr("common.f.waarschuwingen") : tr("p.pbs.alles_in_orde")}
        tone={crit > 0 ? "red" : o.warnings.length > 0 ? "amber" : "green"}
      />
    </div>
  );
}

// Spark is het gebruik van een datastore over de laatste maand.
function Spark({ d }: { d: PbsDatastoreUsage }) {
  const pts = (d.history ?? []).map((v, i) => [i, v] as const).filter((p): p is readonly [number, number] => p[1] !== null && p[1] !== undefined);
  if (pts.length < 2) return null;
  const n = (d.history ?? []).length - 1 || 1;
  const path = pts.map(([i, v], k) => `${k ? "L" : "M"}${((i / n) * 100).toFixed(1)},${(30 - v * 30).toFixed(1)}`).join(" ");
  return (
    <svg viewBox="0 0 100 30" preserveAspectRatio="none" className="h-6 w-24 text-sky-600 dark:text-sky-400" aria-label={tr("p.pbs.verloop_van_het_gebruik")}>
      <path d={path} fill="none" stroke="currentColor" strokeWidth="1.5" vectorEffect="non-scaling-stroke" />
    </svg>
  );
}

function fullIn(d: PbsDatastoreUsage) {
  const t = d["estimated-full-date"];
  if (!t) return "–";
  if (t < 0) return tr("common.nooit");
  const days = Math.round((t * 1000 - Date.now()) / 86_400_000);
  if (days <= 0) return tr("common.nu_2");
  if (days > 730) return tr("p.pbs.meer_dan_2_jaar");
  return tr("p.pbs.dagen", { days });
}

function DatastoresCard({ o }: { o: PbsOverview }) {
  return (
    <Card title={tr("p.pbs.datastores")}>
      {o.datastores.length === 0 ? (
        <Empty>{tr("p.pbs.nog_geen_datastore")}</Empty>
      ) : (
        <div className="relative -mx-4 overflow-x-auto sm:mx-0">
          <table className={tableClass}>
            <thead>
              <tr>
                <th className={thClass}>{tr("common.naam")}</th>
                <th className={thClass}>{tr("common.gebruik")}</th>
                <th className={cx(thClass, "hidden sm:table-cell")}>{tr("common.vrij")}</th>
                <th className={cx(thClass, "hidden md:table-cell")}>{tr("p.pbs.verloop")}</th>
                <th className={thClass}>{tr("p.pbs.vol_over")}</th>
                <th className={cx(thClass, "hidden lg:table-cell")}>{tr("p.pbs.ontdubbeling")}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
              {o.datastores.map((d) => {
                const gc = d["gc-status"];
                const dedup = gc && gc["disk-bytes"] ? (gc["index-data-bytes"] ?? 0) / gc["disk-bytes"] : 0;
                return (
                  <tr key={d.store}>
                    <td className={cx(tdClass, "font-medium")}>
                      {d.store}
                      {d["mount-status"] === "notmounted" && (
                        <span className="ml-2">
                          <Badge tone="amber">{tr("p.pbs.niet_aangekoppeld")}</Badge>
                        </span>
                      )}
                    </td>
                    <td className={cx(tdClass, "min-w-40")}>
                      {d.error ? <span className="text-red-600 dark:text-red-400">{d.error}</span> : <Meter value={pct(d.used, d.total)} label={tr("p.pbs.gebruik", { store: d.store })} />}
                    </td>
                    <td className={cx(tdClass, "hidden whitespace-nowrap tabular-nums sm:table-cell")}>{formatBytes(d.avail)}</td>
                    <td className={cx(tdClass, "hidden md:table-cell")}>
                      <Spark d={d} />
                    </td>
                    <td className={cx(tdClass, "whitespace-nowrap")}>{fullIn(d)}</td>
                    <td className={cx(tdClass, "hidden whitespace-nowrap tabular-nums lg:table-cell")}>{dedup ? `${dedup.toFixed(1)}×` : "–"}</td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </Card>
  );
}

function MachineCard({ o }: { o: PbsOverview }) {
  const s = o.status;
  if (!s) return <Card title={tr("common.machine")}><Alert kind="info">{tr("p.pbs.de_status_van_de_machine")}</Alert></Card>;
  return (
    <Card title={tr("common.machine")}>
      <dl className="space-y-2 text-sm">
        <Row k="CPU">
          <Meter value={s.cpu * 100} label="CPU" />
        </Row>
        <Row k={tr("common.geheugen")}>
          <Meter value={pct(s.memory.used, s.memory.total)} label={tr("common.geheugen")} />
        </Row>
        <Row k={tr("p.pbs.systeemschijf")}>
          <Meter value={pct(s.root.used, s.root.total)} warn={80} crit={90} label={tr("p.pbs.systeemschijf")} />
        </Row>
        <Row k={tr("p.pbs.io_wachten")}>{(s.wait * 100).toFixed(1)}%</Row>
        <Row k={tr("common.load")}>{(s.loadavg ?? []).map((l) => l.toFixed(2)).join(" · ")}</Row>
        <Row k={tr("common.uptime")}>{uptime(s.uptime)}</Row>
        <Row k={tr("p.pbs.cpu_model")}>
          {tr("p.pbs.threads", { model: s.cpuinfo.model, cpus: s.cpuinfo.cpus })}</Row>
        <Row k={tr("p.pbs.kernel")}>{s.kversion}</Row>
        <Row k={tr("p.pbs.abonnement")}>{o.subscription === "active" ? tr("p.pbs.actief") : o.subscription ? tr("p.pbs.geen_no_subscription") : "–"}</Row>
        <Row k={tr("p.pbs.fingerprint")}>
          <span className="font-mono text-xs break-all">{s.info.fingerprint}</span>
        </Row>
      </dl>
    </Card>
  );
}

function Row({ k, children }: { k: string; children: React.ReactNode }) {
  return (
    <div className="grid grid-cols-[7.5rem_1fr] items-center gap-2">
      <dt className="text-slate-500">{k}</dt>
      <dd className="min-w-0">{children}</dd>
    </div>
  );
}

function JobsCard({ o }: { o: PbsOverview }) {
  return (
    <Card title={tr("p.pbs.jobs")}>
      {o.jobs.length === 0 ? (
        <Empty>{tr("p.pbs.nog_geen_jobs_plan_garbage")}</Empty>
      ) : (
        <div className="relative -mx-4 overflow-x-auto sm:mx-0">
          <table className={tableClass}>
            <thead>
              <tr>
                <th className={thClass}>{tr("common.soort")}</th>
                <th className={thClass}>{tr("common.job")}</th>
                <th className={cx(thClass, "hidden sm:table-cell")}>{tr("common.schema")}</th>
                <th className={thClass}>{tr("common.laatste_keer")}</th>
                <th className={cx(thClass, "hidden md:table-cell")}>{tr("common.volgende")}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
              {o.jobs.map((j) => {
                const st = j["last-run-state"];
                const bad = !!st && st !== "OK" && !st.startsWith("WARNINGS");
                return (
                  <tr key={j.kind + j.id} className={cx(bad && "bg-red-50/40 dark:bg-red-950/20")}>
                    <td className={tdClass}>{jobKindLabel[j.kind]}</td>
                    <td className={tdClass}>
                      <span className="font-medium">{j.kind === "gc" ? j.store : j.id}</span>
                      {j.kind !== "gc" && <span className="ml-1 text-xs text-slate-500">{j.store}</span>}
                      {j.disable && (
                        <span className="ml-2">
                          <Badge>{tr("common.uit")}</Badge>
                        </span>
                      )}
                    </td>
                    <td className={cx(tdClass, "hidden font-mono text-xs sm:table-cell")}>{j.schedule || "–"}</td>
                    <td className={cx(tdClass, "whitespace-nowrap")}>
                      {st ? <Badge tone={bad ? "red" : st === "OK" ? "green" : "amber"}>{st.length > 40 ? st.slice(0, 40) + "…" : st}</Badge> : "–"}
                      <span className="ml-2 text-xs text-slate-500">{when(j["last-run-endtime"])}</span>
                    </td>
                    <td className={cx(tdClass, "hidden whitespace-nowrap text-slate-500 md:table-cell")}>{when(j["next-run"])}</td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </Card>
  );
}
