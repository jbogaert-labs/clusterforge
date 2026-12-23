"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import { BigResult } from "@/components/backups/Verify";
import { Checks, reportHref } from "@/components/failover/Failover";
import { CopyBlock } from "@/components/inventory/InstallAgent";
import { formatBytes, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Modal } from "@/components/Modal";
import { Alert, Badge, Button, Card, cx } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { backupTimeFmt } from "@/lib/backups";
import {
  minutesText,
  useDisasterPreview,
  useRunDisaster,
  type DisasterScenario,
  type DRPlan,
  type DRReport,
} from "@/lib/disaster";
import { list, probeText, type TestRun } from "@/lib/failover";
import { duration } from "@/lib/verify";
import { tr, fmtLocale, hours } from "@/lib/tr";

const linkClass = "text-brand-600 hover:underline dark:text-brand-500";
const dlClass = "grid gap-x-4 gap-y-2.5 text-sm sm:grid-cols-[9rem_1fr]";
const fmt = new Intl.DateTimeFormat(fmtLocale(), { dateStyle: "medium", timeStyle: "short" });

// FixCommands zijn de commando's die de bridge op de host afsluiten.
function FixCommands({ fix, host, bridge }: { fix: string[]; host: string; bridge: string }) {
  if (fix.length === 0) return null;
  return (
    <div className="space-y-2 text-sm">
      <p>
        {tr("c.disaster.rehearsal.draai_dit_als_root_op")}{" "}{host || tr("c.disaster.rehearsal.de_proxmox_host")}{tr("c.disaster.rehearsal.het_maakt_een_bridge_zonder", { bridge })}</p>
      <CopyBlock text={fix.join("\n")} />
    </div>
  );
}

// Target toont een meting tegen haar doel.
function Target({ value, target, met, unit }: { value: string; target: number; met: boolean | null; unit: "min" | "u" }) {
  return (
    <span className="inline-flex flex-wrap items-center gap-2">
      <span className="tabular-nums">{value}</span>
      {target > 0 ? (
        <>
          <span className="text-slate-500">{tr("c.disaster.rehearsal.doel")}{" "}{unit === "min" ? minutesText(target) : `${hours(target)}`}</span>
          {met !== null && <Badge tone={met ? "green" : "amber"}>{met ? tr("c.disaster.rehearsal.gehaald") : tr("c.disaster.rehearsal.niet_gehaald")}</Badge>}
        </>
      ) : (
        <span className="text-slate-500">{tr("c.disaster.rehearsal.geen_doel")}</span>
      )}
    </span>
  );
}

// PlanTable toont per node welke back-up teruggaat.
function PlanTable({ p }: { p: DRPlan }) {
  return (
    <div className="overflow-x-auto">
      <table className={tableClass}>
        <thead className="border-b border-slate-200 dark:border-slate-800">
          <tr>
            <th className={thClass}>{tr("common.node")}</th>
            <th className={thClass}>{tr("common.back_up")}</th>
            <th className={thClass}>{tr("c.disaster.rehearsal.vraagt")}</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
          {p.nodes.map((n) => (
            <tr key={n.node_id}>
              <td className={tdClass}>
                {n.hostname}
                <span className="block text-xs text-slate-500">
                  VM {n.source_vmid}
                  {n.address && ` · ${n.address}`}
                </span>
              </td>
              <td className={tdClass}>
                {backupTimeFmt.format(new Date(n.backup_time))}
                <span className="block text-xs text-slate-500">
                  {n.backup_storage} · {formatBytes(n.size_bytes)}
                </span>
              </td>
              <td className={`${tdClass} text-xs whitespace-nowrap text-slate-600 dark:text-slate-400`}>
                {n.memory_bytes > 0 ? tr("common.f.geheugen", { v: formatBytes(n.memory_bytes) }) : "–"}
                {n.disk_bytes > 0 && <span className="block">{tr("c.disaster.rehearsal.schijf", { formatBytes: formatBytes(n.disk_bytes) })}</span>}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

// RehearsalStart doet de voorcontrole van een DR-repetitie en start haar.
// Ze raakt het echte cluster niet, dus er is geen slug om in te tikken.
export function RehearsalStart({ s, onClose }: { s: DisasterScenario; onClose: () => void }) {
  const preview = useDisasterPreview(s.id, true);
  const run = useRunDisaster();
  const router = useRouter();
  const p = preview.data;
  const plan = p?.rehearsal ?? null;
  const err = run.error instanceof ApiError ? run.error : null;
  const failed = p?.checks.filter((c) => !c.ok && !c.warning).length ?? 0;
  return (
    <Modal title={tr("c.disaster.rehearsal.dr_repetitie", { name: s.name })} onClose={onClose} wide>
      <div className="space-y-4 text-sm">
        {preview.isLoading && <p className="text-slate-500">{tr("c.disaster.rehearsal.voorcontrole")}</p>}
        {preview.error && <Alert>{preview.error.message}</Alert>}
        {p && plan && (
          <>
            <p>
              {tr("c.disaster.rehearsal.clusterforge_zet_elke_node_van", { cluster_name: plan.cluster_name })}{plan.host && ` op ${plan.host}`}{tr("c.disaster.rehearsal.met_de_netwerkkaarten_aan_de", { bridge: plan.bridge })}</p>
            {plan.nodes.length > 0 && <PlanTable p={plan} />}
            <dl className={dlClass}>
              {plan.host && (
                <>
                  <dt className="text-slate-500">{tr("common.waar")}</dt>
                  <dd>
                    {tr("c.disaster.rehearsal.storage", { host: plan.host, storage: plan.storage })}<span className="text-slate-500"> ({plan.connection})</span>
                  </dd>
                </>
              )}
              {plan.vips.length > 0 && (
                <>
                  <dt className="text-slate-500">{tr("c.disaster.rehearsal.controle")}</dt>
                  <dd>
                    {plan.vips.map((v) => (
                      <span key={v.address} className="block">
                        VIP <span className="font-mono">{v.address}</span> {" "}{tr("c.disaster.rehearsal.heeft_een_houder_en")}{" "}{probeText(v.probe)}
                      </span>
                    ))}
                  </dd>
                </>
              )}
              <dt className="text-slate-500">{tr("c.disaster.rehearsal.rpo_nu")}</dt>
              <dd>
                <Target
                  value={plan.nodes.length ? duration(plan.rpo_seconds) : "–"}
                  target={plan.rpo_target_hours}
                  met={plan.nodes.length && plan.rpo_target_hours ? plan.rpo_seconds <= plan.rpo_target_hours * 3600 : null}
                  unit="u"
                />
              </dd>
              <dt className="text-slate-500">{tr("c.disaster.rehearsal.rto_doel")}</dt>
              <dd>{plan.rto_target_minutes > 0 ? minutesText(plan.rto_target_minutes) : tr("c.disaster.rehearsal.geen_doel")}</dd>
            </dl>
            <details open={failed > 0} className="rounded-md border border-slate-200 p-3 dark:border-slate-800">
              <summary className="cursor-pointer font-medium">
                {tr("common.voorcontrole")}{" "}
                <span className="font-normal text-slate-500">
                  {failed === 0
                    ? tr("common.alle_controles_in_orde", { count: p.checks.length })
                    : tr("common.van_controles_mislukt", { failed, count: p.checks.length })}
                </span>
              </summary>
              <div className="mt-3">
                <Checks checks={p.checks} />
              </div>
            </details>
            <FixCommands fix={plan.fix} host={plan.host} bridge={plan.bridge} />
          </>
        )}
        {err?.code === "precheck_failed" && err.checks ? (
          <div className="space-y-2">
            <Alert>{tr("c.disaster.rehearsal.de_dr_repetitie_start_niet")}</Alert>
            <Checks checks={err.checks} />
          </div>
        ) : (
          run.error && <Alert>{run.error.message}</Alert>
        )}
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button
            disabled={!p?.ok || run.isPending}
            onClick={async () => {
              const r = await run.mutateAsync({ id: s.id, confirm: [] }).catch(() => null);
              if (r) router.push(reportHref(r.id));
            }}
          >
            {run.isPending ? tr("c.disaster.rehearsal.voorcontrole") : tr("c.disaster.rehearsal.repetitie_starten")}
          </Button>
        </div>
      </div>
    </Modal>
  );
}

// RehearsalReportView is het rapport van een DR-repetitie: RTO en RPO
// tegen de doelen, per node wat er terugkwam, en het VIP in de sandbox.
export function RehearsalReportView({ run, d }: { run: TestRun; d: DRReport }) {
  const active = !run.result;
  return (
    <>
      <Card>
        <div className="flex flex-wrap items-start gap-4">
          <BigResult run={run} />
          <p
            className={cx(
              "min-w-56 flex-1 text-sm leading-6",
              run.result === "fail" || run.result === "error" ? "text-red-700 dark:text-red-300" : "",
            )}
          >
            {run.summary || (run.job_status === "queued" ? tr("c.disaster.rehearsal.de_repetitie_wacht_op_haar") : tr("c.disaster.rehearsal.de_repetitie_loopt"))}
          </p>
        </div>
        <dl className={cx(dlClass, "mt-5")}>
          <dt className="text-slate-500">{tr("common.cluster")}</dt>
          <dd>
            {run.cluster_id ? (
              <Link href={`/clusters/detail?id=${run.cluster_id}`} className={linkClass}>
                {d.cluster_name}
              </Link>
            ) : (
              d.cluster_name
            )}
            {d.environment && <span className="text-slate-500"> · {d.environment}</span>}
          </dd>
          <dt className="text-slate-500">{tr("common.waar")}</dt>
          <dd>
            {d.host ? (
              <>
                {tr("c.disaster.rehearsal.storage_bridge", { host: d.host, storage: d.storage, bridge: d.bridge })}{d.connection && <span className="text-slate-500"> ({d.connection})</span>}
              </>
            ) : (
              <>{tr("c.disaster.rehearsal.bridge", { bridge: d.bridge })}</>
            )}
          </dd>
          <dt className="text-slate-500">RTO</dt>
          <dd>
            <Target
              value={
                d.rto_seconds !== null
                  ? duration(d.rto_seconds)
                  : active
                    ? tr("c.disaster.rehearsal.wordt_gemeten")
                    : tr("c.disaster.rehearsal.niet_gehaald_het_cluster_kwam")
              }
              target={d.rto_target_minutes}
              met={d.rto_met}
              unit="min"
            />
            <span className="block text-xs text-slate-500">{tr("c.disaster.rehearsal.van_de_start_van_het")}</span>
          </dd>
          <dt className="text-slate-500">RPO</dt>
          <dd>
            <Target
              value={d.rpo_seconds !== null ? duration(d.rpo_seconds) : "–"}
              target={d.rpo_target_hours}
              met={d.rpo_met}
              unit="u"
            />
            <span className="block text-xs text-slate-500">{tr("c.disaster.rehearsal.de_leeftijd_van_de_oudste")}</span>
          </dd>
          {(d.restore_seconds !== null || d.boot_seconds !== null) && (
            <>
              <dt className="text-slate-500">{tr("c.disaster.rehearsal.fasen")}</dt>
              <dd className="tabular-nums">
                {[
                  d.restore_seconds !== null && tr("c.disaster.rehearsal.terugzetten", { v: duration(d.restore_seconds) }),
                  d.boot_seconds !== null && tr("c.disaster.rehearsal.opstarten", { v: duration(d.boot_seconds) }),
                  d.check_seconds !== null && tr("c.disaster.rehearsal.controleren", { v: duration(d.check_seconds) }),
                  d.cleanup_seconds !== null && tr("c.disaster.rehearsal.opruimen", { v: duration(d.cleanup_seconds) }),
                ]
                  .filter(Boolean)
                  .join(", ")}
              </dd>
            </>
          )}
          {d.aborted && (
            <>
              <dt className="text-slate-500">{tr("c.disaster.rehearsal.afgebroken")}</dt>
              <dd className="text-red-700 dark:text-red-300">{tr("c.disaster.rehearsal.alle_sandboxes_zijn_meteen_hard", { aborted: d.aborted })}</dd>
            </>
          )}
          {run.finished_at && (
            <>
              <dt className="text-slate-500">{tr("common.klaar")}</dt>
              <dd>
                {fmt.format(new Date(run.finished_at))}
                {d.destroyed_at && (
                  <span className="text-slate-500"> {" "}{tr("c.disaster.rehearsal.sandboxes_verwijderd_om")}{" "}{fmt.format(new Date(d.destroyed_at))}</span>
                )}
              </dd>
            </>
          )}
        </dl>
      </Card>
      {d.fix.length > 0 && (
        <Card title={tr("c.disaster.rehearsal.bridge_afsluiten")}>
          <FixCommands fix={d.fix} host={d.host} bridge={d.bridge} />
        </Card>
      )}
      {d.nodes.length > 0 && (
        <Card title={tr("common.nodes")}>
          <div className="overflow-x-auto">
            <table className={tableClass}>
              <thead className="border-b border-slate-200 dark:border-slate-800">
                <tr>
                  <th className={thClass}>{tr("common.node")}</th>
                  <th className={thClass}>{tr("common.back_up")}</th>
                  <th className={thClass}>{tr("c.disaster.rehearsal.sandbox")}</th>
                  <th className={thClass}>{tr("c.disaster.rehearsal.terug_na")}</th>
                  <th className={thClass}>{tr("c.disaster.rehearsal.adressen")}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {d.nodes.map((n) => (
                  <tr key={n.node_id}>
                    <td className={tdClass}>
                      <Link href={`/nodes/detail?id=${n.node_id}`} className={linkClass}>
                        {n.hostname}
                      </Link>
                      <span className="block text-xs text-slate-500">{tr("c.disaster.rehearsal.bron_vm", { source_vmid: n.source_vmid })}</span>
                    </td>
                    <td className={`${tdClass} whitespace-nowrap`}>{backupTimeFmt.format(new Date(n.backup_time))}</td>
                    <td className={`${tdClass} whitespace-nowrap`}>
                      {n.sandbox_vmid !== null ? `VM ${n.sandbox_vmid}` : "–"}
                      {n.sandbox_vmid !== null && (
                        <span className="block text-xs text-slate-500">
                          {n.destroyed ? tr("c.disaster.rehearsal.verwijderd") : active ? tr("c.disaster.rehearsal.bestaat") : tr("c.disaster.rehearsal.nog_niet_verwijderd")}
                        </span>
                      )}
                    </td>
                    <td className={`${tdClass} text-xs whitespace-nowrap tabular-nums`}>
                      {n.restore_seconds !== null ? tr("c.disaster.rehearsal.teruggezet", { v: duration(n.restore_seconds) }) : "–"}
                      {n.boot_seconds !== null && <span className="block">{tr("c.disaster.rehearsal.opgestart", { duration: duration(n.boot_seconds) })}</span>}
                    </td>
                    <td className={`${tdClass} font-mono text-xs`}>
                      {n.addresses.length ? (
                        n.addresses.join(", ")
                      ) : (
                        <span className="font-sans text-slate-500 dark:text-slate-400">{tr("c.disaster.rehearsal.niet_gemeld")}</span>
                      )}
                      {n.agent_version && <span className="block font-sans text-slate-500">{tr("c.disaster.rehearsal.cf_agent", { agent_version: n.agent_version })}</span>}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          {d.vips.length > 0 && (
            <ul className="mt-4 space-y-1 text-sm">
              {d.vips.map((v) => (
                <li key={v.address}>
                  VIP <span className="font-mono">{v.address}</span>:{" "}
                  {!v.checked
                    ? tr("c.disaster.rehearsal.niet_gecontroleerd")
                    : v.holders.length === 1
                      ? tr("c.disaster.rehearsal.houder", { v: v.holders[0] })
                      : v.holders.length === 0
                        ? active
                          ? tr("c.disaster.rehearsal.nog_geen_houder")
                          : tr("c.disaster.rehearsal.geen_houder")
                        : tr("c.disaster.rehearsal.split_brain_in_de_sandbox", { v: list(v.holders) })}
                  {v.probe_ok !== null && (
                    <span className={v.probe_ok ? "text-emerald-700 dark:text-emerald-400" : "text-red-700 dark:text-red-300"}>
                      {" "}
                      · {v.probe} {v.probe_ok ? tr("common.in_orde_2") : tr("common.mislukt")}
                    </span>
                  )}
                </li>
              ))}
            </ul>
          )}
        </Card>
      )}
      {run.checks.length > 0 && (
        <Card title={tr("common.controles")}>
          <Checks checks={run.checks} />
        </Card>
      )}
      {run.timeline.length > 0 && (
        <Card title={tr("common.tijdlijn")}>
          <ol className="space-y-1 text-sm">
            {run.timeline.map((e, i) => (
              <li key={i} className="grid grid-cols-[5.5rem_1fr] gap-2">
                <span className="text-right text-slate-500 tabular-nums">+{duration(e.t_ms / 1000)}</span>
                <span>{e.text}</span>
              </li>
            ))}
          </ol>
        </Card>
      )}
    </>
  );
}
