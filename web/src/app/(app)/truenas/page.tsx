"use client";

import { Suspense, useState } from "react";
import { Empty, formatBytes, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Meter, uptime } from "@/components/pve/bits";
import { Tile as Win, TileGrid } from "@/components/Tiles";
import { TrueNASGate, tnTime, useTrueNASRunner } from "@/components/truenas-bits";
import { Alert, Badge, Button, Card, Input, PageHeader } from "@/components/ui";
import { useMe } from "@/lib/auth";
import { tempOf, tnDate, useTrueNASGet, useTrueNASOverview, type TNAlert, type TNPool, type TrueNASOverview, type TrueNASServer } from "@/lib/truenas";
import { tr } from "@/lib/tr";

export default function TrueNASPage() {
  return (
    <div className="space-y-6">
      <PageHeader
        title="TrueNAS"
        description={tr("p.truenas.je_truenas_in_een_blik")}
      />
      <Suspense>
        <TrueNASGate>{(s) => <OverviewView key={s.node_id} srv={s} />}</TrueNASGate>
      </Suspense>
    </div>
  );
}

function OverviewView({ srv }: { srv: TrueNASServer }) {
  const o = useTrueNASOverview(srv.node_id);
  const me = useMe();
  const admin = me.data?.user.role === "admin";
  const runner = useTrueNASRunner(srv.node_id);
  return (
    <QueryState q={o}>
      {o.data && (
        <div className="space-y-6">
          {!srv.persistent && (
            <Alert kind="info">
              {tr("p.truenas.de_agent_staat_nog_niet")}</Alert>
          )}
          {runner.banner}
          {o.data.warnings.length > 0 && (
            <Card title={tr("common.aandacht_nodig")}>
              <ul className="space-y-1.5 text-sm">
                {o.data.warnings.map((w) => (
                  <li key={w.text} className="flex items-start gap-2">
                    <Badge tone={w.level === "critical" ? "red" : "amber"}>{w.level === "critical" ? tr("common.ernstig") : tr("common.let_op")}</Badge>
                    <span>{w.text}</span>
                  </li>
                ))}
              </ul>
            </Card>
          )}
          <TileGrid>
            <Win wide>
              <PoolsCard o={o.data} admin={admin} runner={runner} />
            </Win>
            <Win>
              <SystemCard o={o.data} />
            </Win>
            <Win wide>
              <DisksCard o={o.data} admin={admin} runner={runner} />
            </Win>
            <Win>
              <AlertsCard alerts={o.data.parts.alerts ?? []} admin={admin} runner={runner} />
            </Win>
            <Win wide>
              <JobsCard o={o.data} admin={admin} runner={runner} />
            </Win>
            <Win>
              <UpdatesCard srv={srv} current={o.data.parts.system?.version ?? srv.version} admin={admin} runner={runner} />
            </Win>
          </TileGrid>
          {Object.keys(o.data.errors).length > 0 && (
            <p className="text-xs text-slate-500">
              {tr("p.truenas.niet_gelezen")}{" "}
              {Object.entries(o.data.errors)
                .map(([k, v]) => `${k} (${v})`)
                .join(" · ")}
            </p>
          )}
        </div>
      )}
    </QueryState>
  );
}

type Runner = ReturnType<typeof useTrueNASRunner>;

function SystemCard({ o }: { o: TrueNASOverview }) {
  const s = o.parts.system;
  const boot = o.parts.boot;
  return (
    <Card title={tr("common.machine")}>
      {!s ? (
        <Empty>{tr("p.truenas.niet_gelezen_2")}</Empty>
      ) : (
        <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-sm">
          <dt className="text-slate-500">{tr("common.versie")}</dt>
          <dd>{s.version ?? o.server.version}</dd>
          <dt className="text-slate-500">{tr("common.naam")}</dt>
          <dd>{s.hostname}</dd>
          <dt className="text-slate-500">{tr("p.truenas.hardware")}</dt>
          <dd>{[s.system_manufacturer, s.system_product].filter(Boolean).join(" ") || "–"}</dd>
          <dt className="text-slate-500">CPU</dt>
          <dd>
            {s.model} {s.cores ? `(${s.cores} threads)` : ""}
          </dd>
          <dt className="text-slate-500">{tr("common.geheugen")}</dt>
          <dd>
            {s.physmem ? formatBytes(s.physmem) : "–"}
            {s.ecc_memory ? " ECC" : ""}
          </dd>
          <dt className="text-slate-500">{tr("common.load")}</dt>
          <dd>{s.loadavg?.map((l) => l.toFixed(2)).join(" / ") ?? "–"}</dd>
          <dt className="text-slate-500">{tr("common.uptime")}</dt>
          <dd>{uptime(Math.round(s.uptime_seconds ?? 0))}</dd>
          <dt className="text-slate-500">{tr("p.truenas.boot_pool")}</dt>
          <dd>{boot?.status ?? "–"}</dd>
          <dt className="text-slate-500">{tr("common.agent")}</dt>
          <dd>
            {o.server.agent_version} {o.server.persistent ? tr("p.truenas.blijft_bij_updates") : tr("p.truenas.nog_niet_blijvend")}
          </dd>
        </dl>
      )}
    </Card>
  );
}

function scanText(p: TNPool) {
  const sc = p.scan;
  if (!sc || !sc.function) return tr("p.truenas.nog_geen_scrub");
  const what = sc.function === "SCRUB" ? tr("p.truenas.scrub") : sc.function === "RESILVER" ? tr("p.truenas.resilver") : sc.function;
  if (sc.state === "SCANNING") return tr("p.truenas.bezig_2", { what, v: Math.round(sc.percentage ?? 0) });
  const end = tnDate(sc.end_time);
  return `${what} ${end ? tnTime.format(end) : ""} · ` + tr("common.f.n_fouten", { count: sc.errors ?? 0 });
}

function PoolsCard({ o, admin, runner }: { o: TrueNASOverview; admin: boolean; runner: Runner }) {
  const pools = o.parts.pools ?? [];
  return (
    <Card title={tr("p.truenas.pools")}>
      {pools.length === 0 ? (
        <Empty>{tr("p.truenas.geen_pools")}</Empty>
      ) : (
        <div className="overflow-x-auto">
          <table className={tableClass}>
            <thead>
              <tr>
                <th className={thClass}>{tr("p.truenas.pool")}</th>
                <th className={thClass}>{tr("common.toestand")}</th>
                <th className={thClass}>{tr("common.gebruik")}</th>
                <th className={thClass}>{tr("p.truenas.scrub")}</th>
                {admin && <th className={thClass} />}
              </tr>
            </thead>
            <tbody>
              {pools.map((p) => {
                const used = p.size ? ((p.allocated ?? 0) * 100) / p.size : 0;
                const scanning = p.scan?.state === "SCANNING" && p.scan.function === "SCRUB";
                return (
                  <tr key={p.name}>
                    <td className={tdClass}>
                      <span className="font-medium">{p.name}</span>
                    </td>
                    <td className={tdClass}>
                      <Badge tone={p.status === "ONLINE" && p.healthy ? "green" : "red"}>{p.status}</Badge>
                      {p.status_detail && <div className="mt-1 text-xs text-slate-500">{p.status_detail}</div>}
                    </td>
                    <td className={tdClass}>
                      <Meter value={used} warn={80} crit={90} label={tr("p.truenas.gebruik", { name: p.name })} />
                      <div className="text-xs text-slate-500">
                        {tr("common.van_3", { formatBytes: formatBytes(p.allocated ?? 0), formatBytes2: formatBytes(p.size ?? 0) })}{p.fragmentation ? ` · fragmentatie ${p.fragmentation}%` : ""}
                      </div>
                    </td>
                    <td className={tdClass}>
                      <span className="text-sm">{scanText(p)}</span>
                    </td>
                    {admin && (
                      <td className={tdClass}>
                        <Button
                          variant="secondary"
                          disabled={runner.pending}
                          onClick={() => runner.run({ method: "pool.scrub.scrub", args: [p.name, scanning ? "STOP" : "START"] })}
                        >
                          {scanning ? tr("p.truenas.scrub_stoppen") : tr("p.truenas.scrub_starten")}
                        </Button>
                      </td>
                    )}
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

function DisksCard({ o, admin, runner }: { o: TrueNASOverview; admin: boolean; runner: Runner }) {
  const disks = [...(o.parts.disks ?? [])].sort((a, b) => a.name.localeCompare(b.name, "nl", { numeric: true }));
  const temps = o.parts.temps ?? {};
  const smart = new Map((o.parts.smart ?? []).map((s) => [s.disk ?? s.identifier ?? "", s.tests?.[0]]));
  return (
    <Card title={tr("p.truenas.schijven") + `${disks.length ? ` · ${disks.length}` : ""}`}>
      {disks.length === 0 ? (
        <Empty>{tr("p.truenas.geen_schijven_gelezen")}</Empty>
      ) : (
        <div className="overflow-x-auto">
          <table className={tableClass}>
            <thead>
              <tr>
                <th className={thClass}>{tr("common.schijf_2")}</th>
                <th className={thClass}>{tr("common.model")}</th>
                <th className={thClass}>{tr("common.grootte")}</th>
                <th className={thClass}>{tr("p.truenas.pool")}</th>
                <th className={thClass}>{tr("p.truenas.temp")}</th>
                <th className={thClass}>{tr("p.truenas.laatste_smart_test")}</th>
                {admin && <th className={thClass} />}
              </tr>
            </thead>
            <tbody>
              {disks.map((d) => {
                const t = tempOf(temps[d.name]);
                const last = smart.get(d.name) ?? smart.get(d.identifier);
                const bad = last?.status && !["SUCCESS", "RUNNING"].includes(last.status);
                return (
                  <tr key={d.identifier}>
                    <td className={tdClass}>
                      <span className="font-medium">{d.name}</span>
                      <div className="text-xs text-slate-500">{d.serial}</div>
                    </td>
                    <td className={tdClass}>
                      {d.model} <span className="text-xs text-slate-500">{d.type}</span>
                    </td>
                    <td className={tdClass}>{formatBytes(d.size ?? 0)}</td>
                    <td className={tdClass}>{d.pool ?? "–"}</td>
                    <td className={tdClass}>
                      {t == null ? "–" : <Badge tone={t >= 55 ? "red" : t >= 48 ? "amber" : "slate"}>{Math.round(t)} °C</Badge>}
                    </td>
                    <td className={tdClass}>
                      {last ? (
                        <span>
                          <Badge tone={bad ? "red" : "green"}>{last.status}</Badge> <span className="text-xs text-slate-500">{last.description}</span>
                        </span>
                      ) : (
                        "–"
                      )}
                    </td>
                    {admin && (
                      <td className={tdClass}>
                        <Button
                          variant="ghost"
                          disabled={runner.pending}
                          onClick={() => runner.run({ method: "smart.test.manual_test", args: [[{ identifier: d.identifier, type: "SHORT" }]] })}
                        >
                          {tr("p.truenas.korte_test")}</Button>
                      </td>
                    )}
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

const levelTone = (l: string) => (["CRITICAL", "ALERT", "EMERGENCY", "ERROR"].includes(l) ? "red" : l === "WARNING" ? "amber" : "slate");

function AlertsCard({ alerts, admin, runner }: { alerts: TNAlert[]; admin: boolean; runner: Runner }) {
  const open = alerts.filter((a) => !a.dismissed);
  const dismissed = alerts.length - open.length;
  return (
    <Card title={`${tr("common.meldingen")}${open.length ? ` · ${open.length}` : ""}`}>
      {open.length === 0 ? (
        <p className="text-sm text-slate-500">{tr("p.truenas.geen_open_meldingen")}{dismissed ? ` (${dismissed} weggeklikt)` : ""}.</p>
      ) : (
        <ul className="space-y-2 text-sm">
          {open.map((a) => {
            const d = tnDate(a.datetime);
            return (
              <li key={a.uuid} className="flex items-start gap-2">
                <Badge tone={levelTone(a.level)}>{a.level}</Badge>
                <div className="min-w-0 flex-1">
                  <div className="break-words">{a.formatted}</div>
                  {d && <div className="text-xs text-slate-500">{tnTime.format(d)}</div>}
                </div>
                {admin && (
                  <Button variant="ghost" disabled={runner.pending} onClick={() => runner.run({ method: "alert.dismiss", args: [a.uuid] })}>
                    {tr("p.truenas.wegklikken")}</Button>
                )}
              </li>
            );
          })}
        </ul>
      )}
    </Card>
  );
}

function JobsCard({ o, admin, runner }: { o: TrueNASOverview; admin: boolean; runner: Runner }) {
  const running = o.parts.running ?? [];
  const failed = o.parts.failed ?? [];
  return (
    <Card title={tr("p.truenas.taken_op_truenas")}>
      <h3 className="mb-2 text-sm font-medium">{tr("p.truenas.bezig", { v: running.length ? ` · ${running.length}` : "" })}</h3>
      {running.length === 0 ? (
        <p className="mb-4 text-sm text-slate-500">{tr("p.truenas.niets_bezig")}</p>
      ) : (
        <ul className="mb-4 space-y-2 text-sm">
          {running.map((j) => (
            <li key={j.id} className="flex items-center gap-3">
              <span className="font-mono text-xs">{j.method}</span>
              <span className="flex-1 text-slate-500">{j.progress?.description}</span>
              <span className="w-32">
                <Meter value={j.progress?.percent ?? 0} warn={101} crit={101} />
              </span>
              {admin && (
                <Button variant="ghost" disabled={runner.pending} onClick={() => runner.run({ method: "core.job_abort", args: [j.id] })}>
                  {tr("p.truenas.afbreken")}</Button>
              )}
            </li>
          ))}
        </ul>
      )}
      <h3 className="mb-2 text-sm font-medium">{tr("p.truenas.laatst_mislukt")}</h3>
      {failed.length === 0 ? (
        <p className="text-sm text-slate-500">{tr("p.truenas.geen_mislukte_taken")}</p>
      ) : (
        <ul className="space-y-1.5 text-sm">
          {failed.map((j) => {
            const d = tnDate(j.time_finished ?? j.time_started);
            return (
              <li key={j.id}>
                <span className="font-mono text-xs">{j.method}</span>
                {d && <span className="ml-2 text-xs text-slate-500">{tnTime.format(d)}</span>}
                {j.error && <div className="text-xs break-words text-red-700 dark:text-red-400">{j.error.split("\n")[0]}</div>}
              </li>
            );
          })}
        </ul>
      )}
    </Card>
  );
}

type UpdateCheck = { status?: string; version?: string; changes?: unknown[]; notes?: Record<string, string> };
type UpdateStatus = { status?: { current_version?: { version?: string }; new_version?: { version?: string } | null } };

function UpdatesCard({ srv, current, admin, runner }: { srv: TrueNASServer; current?: string; admin: boolean; runner: Runner }) {
  // update.status exists since TrueNAS 25.10 (and is the only method on 27);
  // update.check_available only on older versions, so ask it only as fallback.
  const neu = useTrueNASGet<UpdateStatus>(srv.node_id, "update.status", undefined, { refetch: false });
  const old = useTrueNASGet<UpdateCheck>(srv.node_id, "update.check_available", undefined, { refetch: false, enabled: neu.isError });
  const [ask, setAsk] = useState<"" | "update" | "reboot">("");
  const [typed, setTyped] = useState("");
  const available = neu.data ? (neu.data.status?.new_version?.version ?? "") : old.data?.status === "AVAILABLE" ? old.data.version || tr("p.truenas.nieuwe_versie") : "";
  const checking = old.isFetching || neu.isFetching;
  const failed = old.isError && neu.isError;
  const method = neu.data ? "update.run" : "update.update";
  const word = ask === "update" ? "update" : "herstarten";
  return (
    <Card title={tr("common.updates")}>
      <p className="text-sm">{tr("p.truenas.nu", { current: current ?? "–" })}</p>
      <p className="mt-1 text-sm">
        {checking ? (
          tr("common.controleren")
        ) : failed ? (
          <span className="text-red-700 dark:text-red-400">{tr("p.truenas.controleren_mislukte")}</span>
        ) : available ? (
          <>
            <Badge tone="amber">{tr("p.truenas.update")}</Badge> {" "}{tr("p.truenas.is_beschikbaar", { available })}</>
        ) : (
          tr("p.truenas.geen_update_beschikbaar")
        )}
      </p>
      <div className="mt-3 flex flex-wrap gap-2">
        <Button variant="secondary" disabled={checking} onClick={() => void (neu.isError ? old.refetch() : neu.refetch())}>
          {tr("p.truenas.opnieuw_controleren")}</Button>
        {admin && available && (
          <Button onClick={() => (setAsk("update"), setTyped(""))} disabled={runner.pending}>
            {tr("p.truenas.bijwerken_en_herstarten")}</Button>
        )}
        {admin && (
          <Button variant="secondary-danger" onClick={() => (setAsk("reboot"), setTyped(""))} disabled={runner.pending}>
            {tr("common.herstarten")}</Button>
        )}
      </div>
      {ask && (
        <div className="mt-3 space-y-2">
          <Alert kind="error">
            {ask === "update"
              ? tr("p.truenas.truenas_installeert_de_update_in")
              : tr("p.truenas.truenas_herstart_shares_zijn_een")}{" "}
            {tr("p.truenas.tik")}{" "}<strong>{word}</strong> over.
          </Alert>
          <Input value={typed} onChange={(e) => setTyped(e.target.value)} aria-label={tr("common.f.overtikken", { name: word })} />
          <div className="flex gap-2">
            <Button
              variant="danger"
              disabled={typed !== word || runner.pending}
              onClick={() =>
                void runner
                  .run(ask === "update" ? { method, args: [{ reboot: true }], confirm: typed } : { method: "system.reboot", args: ["ClusterForge"], confirm: typed })
                  .then((ok) => ok && setAsk(""))
              }
            >
              {ask === "update" ? tr("common.bijwerken") : tr("common.herstarten")}
            </Button>
            <Button variant="secondary" onClick={() => setAsk("")}>
              {tr("common.annuleren")}</Button>
          </div>
        </div>
      )}
    </Card>
  );
}
