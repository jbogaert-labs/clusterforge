"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import { useState, type ReactNode } from "react";
import { Modal } from "@/components/Modal";
import { upgradeCommand } from "@/components/drift/Drift";
import { Checks, reportHref, RunBadge } from "@/components/failover/Failover";
import { CopyBlock } from "@/components/inventory/InstallAgent";
import { ago, formatBytes, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Alert, Badge, Button, Card, Select, cx } from "@/components/ui";
import { backupTimeFmt, useNodeBackups, type BackupItem } from "@/lib/backups";
import { runResults, type TestRun } from "@/lib/failover";
import {
  duration,
  recovery,
  sandboxStates,
  useCleanupSandbox,
  useVerifyNode,
  type BackupSandbox,
  type BackupVerification,
} from "@/lib/verify";
import { agentServerURL } from "@/lib/agentEndpoints";
import { tr, fmtLocale } from "@/lib/tr";

const linkClass = "text-brand-600 hover:underline dark:text-brand-500";
const dateFmt = new Intl.DateTimeFormat(fmtLocale(), { day: "2-digit", month: "2-digit", year: "numeric" });
const timeFmt = new Intl.DateTimeFormat(fmtLocale(), { hour: "2-digit", minute: "2-digit" });
const dlClass = "grid gap-x-4 gap-y-2.5 text-sm sm:grid-cols-[9rem_1fr]";
const dtClass = "text-slate-500";
const none = <span className="text-slate-500 dark:text-slate-400">–</span>;

// deepProblem is de reden dat de diepe controle van een run niet liep,
// als ClusterForge daar stappen voor kan geven.
export function deepProblem(run: TestRun | undefined) {
  return run?.checks.find((c) => c.code === "agent_too_old" || c.code === "exec_forbidden")?.code as
    | "agent_too_old"
    | "exec_forbidden"
    | undefined;
}

function origin() {
  return agentServerURL();
}

// AgentSteps zijn de drie stappen als de back-up geen cf-agent met verify
// heeft: de agent bijwerken, de golden image opnieuw bouwen en een nieuwe
// back-up laten maken.
export function AgentSteps() {
  const o = origin();
  return (
    <ol className="list-decimal space-y-3 pl-5 text-sm">
      <li className="space-y-1.5">
        <p>{tr("c.backups.verify.werk_cf_agent_bij_op")}</p>
        <CopyBlock text={upgradeCommand()} />
      </li>
      <li className="space-y-1.5">
        <p>
          {tr("c.backups.verify.bouw_de_golden_image_opnieuw")}{" "}<code>--vmid</code> {" "}{tr("c.backups.verify.en")}{" "}<code>--storage</code> {" "}{tr("c.backups.verify.als_de_eerste_keer")}</p>
        <CopyBlock text={`curl -fsSL ${o}/install/golden-image.sh | bash -s -- --server ${o} --storage local-lvm --replace`} />
      </li>
      <li>
        <p>
          {tr("c.backups.verify.laat_proxmox_een_nieuwe_back")}</p>
      </li>
    </ol>
  );
}

// ExecRights zegt welk recht het token mist om cf-agent verify in de
// sandbox te starten.
export function ExecRights() {
  return (
    <div className="space-y-1.5 text-sm">
      <p>
        {tr("c.backups.verify.op_proxmox_ve_9_mag")}{" "}<code>VM.GuestAgent.Unrestricted</code>{tr("c.backups.verify.geef_dat_recht_alleen_op")}</p>
      <CopyBlock
        text={`pveum role add ClusterForgeSandbox --privs "VM.GuestAgent.Unrestricted"\npveum acl modify /pool/cf-sandbox --users clusterforge@pve --roles ClusterForgeSandbox`}
      />
      <p className="text-slate-600 dark:text-slate-400">
        {tr("c.backups.verify.op_proxmox_ve_8_valt")}{" "}<code>VM.Monitor</code> {" "}{tr("c.backups.verify.in_de_rol_clusterforge_zoals")}</p>
    </div>
  );
}

// DeepHelp legt uit waarom de diepe controle niet liep en wat je eraan doet.
export function DeepHelp({ run, compact = false }: { run: TestRun | undefined; compact?: boolean }) {
  const problem = deepProblem(run);
  if (!problem) return null;
  return (
    <div className="space-y-3 rounded border border-amber-200 bg-amber-50 px-3 py-3 text-amber-950 dark:border-amber-900 dark:bg-amber-950 dark:text-amber-100">
      <p className="text-sm">
        {problem === "agent_too_old" ? (
          <>
            <span className="font-medium">{tr("c.backups.verify.geen_diepe_controle")}{compact ? tr("c.backups.verify.bij_de_laatste_controle") : ""}.</span> {" "}{tr("c.backups.verify.de_cf_agent_in_deze")}{" "}<code>verify</code> {" "}{tr("c.backups.verify.nog_niet_dus_alleen_terugzetten")}</>
        ) : (
          <>
            <span className="font-medium">{tr("c.backups.verify.geen_diepe_controle")}{compact ? tr("c.backups.verify.bij_de_laatste_controle") : ""}.</span> {" "}{tr("c.backups.verify.het_api_token_mag_in")}</>
        )}
      </p>
      {problem === "agent_too_old" ? <AgentSteps /> : <ExecRights />}
    </div>
  );
}

// verifiable zegt of de back-up van een regel te controleren is: een VM met
// een node, geen container.
export function verifiable(it: BackupItem) {
  return !!it.node && it.guest_type === "qemu";
}

// runningFor is de lopende controle van een node, als die er is.
export function runningFor(runs: TestRun[] | undefined, nodeId: string | undefined) {
  return nodeId ? runs?.find((r) => !r.result && r.node_id === nodeId) : undefined;
}

// LastVerification is de cel "Laatste controle": uitkomst, datum met een
// link naar het rapport en de hersteltijd.
export function LastVerification({
  it,
  running,
  isAdmin,
}: {
  it: BackupItem;
  running?: TestRun;
  isAdmin: boolean;
}) {
  const [open, setOpen] = useState(false);
  const v = it.last_verification;
  let body: ReactNode;
  if (running) {
    body = (
      <span className="inline-flex flex-wrap items-center gap-2">
        <RunBadge run={running} />
        <Link href={reportHref(running.id)} className={linkClass}>
          {tr("c.backups.verify.rapport_volgen")}</Link>
      </span>
    );
  } else if (v) {
    body = <VerificationLine v={v} />;
  } else if (it.guest_type === "lxc") {
    body = <span className="text-xs text-slate-500">{tr("c.backups.verify.container_alleen_versheid")}</span>;
  } else {
    body = <span className="text-slate-500">{tr("c.backups.verify.nog_niet_gecontroleerd")}</span>;
  }
  return (
    <div className="space-y-1">
      {body}
      {isAdmin && verifiable(it) && it.latest && !running && (
        <div>
          <Button variant="ghost" className="-ml-2 px-2 py-1 text-xs" onClick={() => setOpen(true)}>
            {tr("common.nu_controleren")}</Button>
        </div>
      )}
      {open && it.node && <VerifyDialog nodeId={it.node.id} name={it.node.name} onClose={() => setOpen(false)} />}
    </div>
  );
}

function VerificationLine({ v }: { v: BackupVerification }) {
  const r = runResults[v.result];
  return (
    <span className="inline-flex flex-wrap items-center gap-x-2 gap-y-1">
      <span title={v.summary}>
        <Badge tone={r.tone}>{r.label}</Badge>
      </span>
      <Link href={reportHref(v.run_id)} className={cx("tabular-nums", linkClass)}>
        {v.finished_at ? dateFmt.format(new Date(v.finished_at)) : tr("c.backups.verify.rapport")}
      </Link>
      {v.recovery_seconds !== null && (
        <span className="text-xs text-slate-500">{tr("c.backups.verify.hersteltijd", { duration: duration(v.recovery_seconds) })}</span>
      )}
    </span>
  );
}

// VerifyDialog vraagt welke back-up, standaard de nieuwste, en start de
// controle. Daarna gaat het scherm naar het rapport.
export function VerifyDialog({ nodeId, name, onClose }: { nodeId: string; name: string; onClose: () => void }) {
  const backups = useNodeBackups(nodeId);
  const verify = useVerifyNode();
  const router = useRouter();
  const list = backups.data?.backups ?? [];
  const [volid, setVolid] = useState("");
  const chosen = list.find((b) => b.volid === volid) ?? list[0];
  return (
    <Modal title={tr("c.backups.verify.back_up_controleren", { name })} onClose={onClose}>
      <div className="space-y-4 text-sm">
        <p>
          {tr("c.backups.verify.clusterforge_zet_de_back_up", { name })}</p>
        {list.length === 0 ? (
          <p className="text-slate-500">{backups.isLoading ? tr("c.backups.verify.back_ups_laden") : tr("c.backups.verify.er_is_geen_back_up")}</p>
        ) : (
          <div>
            <label htmlFor="verify-volid" className="mb-1 block font-medium text-slate-700 dark:text-slate-300">
              {tr("c.backups.verify.back_up")}</label>
            <Select id="verify-volid" value={chosen?.volid ?? ""} onChange={(e) => setVolid(e.target.value)}>
              {list.map((b, i) => (
                <option key={b.volid} value={b.volid}>
                  {backupTimeFmt.format(new Date(b.time))} · {b.storage} · {formatBytes(b.size)}
                  {i === 0 ? tr("common.f.nieuwste_suffix") : ""}
                </option>
              ))}
            </Select>
            {chosen && <p className="mt-1 font-mono text-xs break-all text-slate-500">{chosen.volid}</p>}
          </div>
        )}
        {verify.error && <Alert>{verify.error.message}</Alert>}
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button
            disabled={verify.isPending || !chosen}
            onClick={async () => {
              const run = await verify
                .mutateAsync({ nodeId, volid: chosen === list[0] ? undefined : chosen?.volid })
                .catch(() => null);
              if (run) router.push(reportHref(run.id));
            }}
          >
            {verify.isPending ? tr("common.starten_2") : tr("c.backups.verify.terugzetten_en_controleren")}
          </Button>
        </div>
      </div>
    </Modal>
  );
}

// SandboxesCard toont de tijdelijke VM's die nog kunnen bestaan; alleen
// zichtbaar als er een is.
export function SandboxesCard({ sandboxes, isAdmin }: { sandboxes: BackupSandbox[]; isAdmin: boolean }) {
  if (sandboxes.length === 0) return null;
  return (
    <Card title={tr("c.backups.verify.sandboxes")}>
      <p className="mb-3 text-sm text-slate-600 dark:text-slate-400">
        {tr("c.backups.verify.tijdelijke_vm_s_van_back")}</p>
      <div className="overflow-x-auto">
        <table className={tableClass}>
          <thead className="border-b border-slate-200 dark:border-slate-800">
            <tr>
              <th className={thClass}>VMID</th>
              <th className={thClass}>{tr("c.backups.verify.proxmox")}</th>
              <th className={thClass}>{tr("c.backups.verify.back_up_van")}</th>
              <th className={thClass}>{tr("common.stand")}</th>
              <th className={thClass}>{tr("c.backups.verify.leeftijd")}</th>
              <th className={thClass} />
            </tr>
          </thead>
          <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
            {sandboxes.map((s) => (
              <SandboxRow key={s.id} s={s} isAdmin={isAdmin} />
            ))}
          </tbody>
        </table>
      </div>
    </Card>
  );
}

function SandboxRow({ s, isAdmin }: { s: BackupSandbox; isAdmin: boolean }) {
  const cleanup = useCleanupSandbox();
  const st = sandboxStates[s.state];
  return (
    <tr>
      <td className={`${tdClass} tabular-nums`}>{s.vmid}</td>
      <td className={tdClass}>
        {s.connection_name}
        <div className="text-xs text-slate-500">
          {s.host || tr("c.backups.verify.host_onbekend")}
          {s.storage && ` · ${s.storage}`}
        </div>
      </td>
      <td className={tdClass}>
        {s.source ? (
          <Link href={`/nodes/detail?id=${s.source.id}`} className={linkClass}>
            {s.source.name}
          </Link>
        ) : (
          `VM ${s.source_vmid}`
        )}
      </td>
      <td className={tdClass}>
        <span className="inline-flex flex-wrap items-center gap-2">
          <Badge tone={st.tone}>{st.label}</Badge>
          {s.running && <span className="text-xs text-slate-500">{tr("c.backups.verify.controle_loopt")}</span>}
        </span>
        {s.error && <div className="mt-1 max-w-xs text-xs break-words text-red-700 dark:text-red-300">{s.error}</div>}
        {cleanup.error && <div className="mt-1 max-w-xs text-xs text-red-700 dark:text-red-300">{cleanup.error.message}</div>}
      </td>
      <td className={`${tdClass} whitespace-nowrap`}>{ago(s.created_at).replace(/ (geleden|ago)$/, "")}</td>
      <td className={`${tdClass} text-right whitespace-nowrap`}>
        <span className="inline-flex items-center gap-2">
          {s.run_id && (
            <Link href={reportHref(s.run_id)} className={`text-xs ${linkClass}`}>
              {tr("c.backups.verify.rapport_2")}</Link>
          )}
          {isAdmin && !s.running && (
            <Button variant="secondary" className="px-2 py-1 text-xs" disabled={cleanup.isPending} onClick={() => cleanup.mutate(s.id)}>
              {cleanup.isPending ? tr("c.backups.verify.opruimen") : tr("common.opruimen")}
            </Button>
          )}
        </span>
      </td>
    </tr>
  );
}

// VerifyHistory is de geschiedenis van de back-upcontroles.
export function VerifyHistory({ runs, showNode = true }: { runs: TestRun[]; showNode?: boolean }) {
  if (runs.length === 0) return <p className="text-sm text-slate-500">{tr("c.backups.verify.nog_geen_back_up_gecontroleerd")}</p>;
  return (
    <div className="overflow-x-auto">
      <table className={tableClass}>
        <thead className="border-b border-slate-200 dark:border-slate-800">
          <tr>
            <th className={thClass}>{tr("common.gestart")}</th>
            {showNode && <th className={thClass}>{tr("common.node")}</th>}
            <th className={thClass}>{tr("common.uitkomst")}</th>
            <th className={thClass}>{tr("c.backups.verify.hersteltijd_2")}</th>
            <th className={thClass}>{tr("c.backups.verify.samenvatting")}</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
          {runs.map((r) => {
            const rec = recovery(r.backup);
            return (
              <tr key={r.id}>
                <td className={`${tdClass} whitespace-nowrap tabular-nums`}>
                  <Link href={reportHref(r.id)} className={linkClass}>
                    {backupTimeFmt.format(new Date(r.created_at))}
                  </Link>
                </td>
                {showNode && (
                  <td className={tdClass}>
                    {r.node_id ? (
                      <Link href={`/nodes/detail?id=${r.node_id}`} className="hover:underline">
                        {r.hostname}
                      </Link>
                    ) : (
                      r.hostname
                    )}
                  </td>
                )}
                <td className={tdClass}>
                  <RunBadge run={r} />
                </td>
                <td className={`${tdClass} whitespace-nowrap tabular-nums`}>{rec !== null ? duration(rec) : none}</td>
                <td className={`${tdClass} max-w-md text-slate-600 dark:text-slate-400`}>
                  {r.summary || (r.job_status === "queued" ? tr("c.backups.verify.wacht_op_zijn_beurt") : tr("c.backups.verify.loopt"))}
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

const bigTones: Record<string, string> = {
  green: "bg-emerald-100 text-emerald-800 dark:bg-emerald-950 dark:text-emerald-300",
  amber: "bg-amber-100 text-amber-800 dark:bg-amber-950 dark:text-amber-300",
  red: "bg-red-100 text-red-800 dark:bg-red-950 dark:text-red-300",
  slate: "bg-slate-100 text-slate-700 dark:bg-slate-800 dark:text-slate-300",
  blue: "bg-brand-50 text-brand-700 dark:bg-slate-800 dark:text-brand-500",
};

export function BigResult({ run }: { run: TestRun }) {
  const r = run.result ? runResults[run.result] : { label: run.job_status === "queued" ? tr("c.backups.verify.big_waiting") : tr("c.backups.verify.big_running"), tone: "blue" };
  return (
    <span className={cx("inline-flex rounded-md px-4 py-2 text-lg font-semibold tracking-wide", bigTones[r.tone])}>{r.label}</span>
  );
}

const phases = [
  { key: "restore_seconds", label: tr("common.terugzetten"), color: "bg-brand-600" },
  { key: "boot_seconds", label: tr("c.backups.verify.opstarten"), color: "bg-violet-600" },
  { key: "check_seconds", label: tr("c.backups.verify.controleren"), color: "bg-emerald-500" },
  { key: "cleanup_seconds", label: tr("common.opruimen"), color: "bg-slate-400" },
] as const;

// BackupReport is het rapport van een back-upcontrole op de gedeelde
// rapportpagina.
export function BackupReport({ run, isAdmin }: { run: TestRun; isAdmin: boolean }) {
  const b = run.backup;
  if (!b) return null;
  const d = b.definition;
  const m = b.measurements;
  const rec = recovery(b);
  const known = phases.filter((p) => m[p.key] !== null);
  const cleanupFailed = run.checks.some((c) => c.name === "Opruimen" && !c.ok);
  const label = (p: (typeof phases)[number]) => (p.key === "cleanup_seconds" && cleanupFailed ? tr("c.backups.verify.opruimen_niet_gelukt") : p.label);
  const total = m.total_seconds ?? known.reduce((n, p) => n + (m[p.key] ?? 0), 0);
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
            {run.summary || (run.job_status === "queued" ? tr("c.backups.verify.de_controle_wacht_op_zijn") : tr("c.backups.verify.de_controle_loopt"))}
          </p>
        </div>
        <dl className={cx(dlClass, "mt-5")}>
          <dt className={dtClass}>{tr("common.node")}</dt>
          <dd>
            {run.node_id ? (
              <Link href={`/nodes/detail?id=${run.node_id}`} className={linkClass}>
                {run.hostname}
              </Link>
            ) : (
              run.hostname
            )}
            {run.cluster_name && <span className="text-slate-500"> {" "}{tr("c.backups.verify.in", { cluster_name: run.cluster_name })}</span>}
          </dd>
          <dt className={dtClass}>{tr("c.backups.verify.back_up")}</dt>
          <dd>
            {d.volid ? (
              <>
                {backupTimeFmt.format(new Date(d.backup_time))} · {d.backup_storage} · {formatBytes(d.size)}
                <span className="text-slate-500">{d.chosen ? tr("common.f.gekozen_suffix") : tr("c.backups.verify.de_nieuwste")}</span>
                <div className="font-mono text-xs break-all text-slate-500">{d.volid}</div>
              </>
            ) : (
              <span className="text-slate-500">{tr("c.backups.verify.nog_niet_gekozen")}</span>
            )}
          </dd>
          <dt className={dtClass}>{tr("c.backups.verify.proxmox")}</dt>
          <dd>
            {d.connection_name || "–"}
            {d.source_vmid > 0 && (
              <span className="text-slate-500">
                {" "}
                {tr("c.backups.verify.bron_vm", { source_vmid: d.source_vmid, v: d.guest_name && ` (${d.guest_name})` })}</span>
            )}
          </dd>
          {rec !== null && (
            <>
              <dt className={dtClass}>{tr("c.backups.verify.hersteltijd_2")}</dt>
              <dd className="tabular-nums">
                {duration(rec)}{" "}
                <span className="text-slate-500">
                  {tr("c.backups.verify.terugzetten_opstarten", { duration: duration(m.restore_seconds), duration2: duration(m.boot_seconds) })}</span>
              </dd>
            </>
          )}
          {m.services_expected > 0 && (
            <>
              <dt className={dtClass}>{tr("c.backups.verify.services")}</dt>
              <dd>
                {tr("c.backups.verify.van_actief", { services_active: m.services_active, services_expected: m.services_expected })}</dd>
            </>
          )}
          {m.databases.length > 0 && (
            <>
              <dt className={dtClass}>{tr("c.backups.verify.databases")}</dt>
              <dd>{m.databases.join(", ")}</dd>
            </>
          )}
          {m.agent_version && (
            <>
              <dt className={dtClass}>cf-agent</dt>
              <dd>
                {m.agent_version} <span className="text-slate-500">{tr("c.backups.verify.in_de_back_up")}</span>
              </dd>
            </>
          )}
          {run.finished_at && (
            <>
              <dt className={dtClass}>{tr("common.klaar")}</dt>
              <dd>{backupTimeFmt.format(new Date(run.finished_at))}</dd>
            </>
          )}
        </dl>
      </Card>
      {(known.length > 0 || run.timeline.length > 0) && (
        <Card title={tr("common.tijdlijn")}>
          <div className="space-y-4">
            {known.length > 0 && total > 0 && (
              <>
                <div className="flex h-6 overflow-hidden rounded bg-slate-100 dark:bg-slate-800" aria-label={tr("c.backups.verify.duur_per_stap")}>
                  {known.map((p) => (
                    <div
                      key={p.key}
                      className={cx("h-full", p.color)}
                      style={{ width: `${((m[p.key] ?? 0) / total) * 100}%`, minWidth: "2px" }}
                      title={`${label(p)}: ${duration(m[p.key])}`}
                    />
                  ))}
                </div>
                <div className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-slate-600 tabular-nums dark:text-slate-400">
                  {known.map((p) => (
                    <span key={p.key} className="inline-flex items-center gap-1.5">
                      <span aria-hidden className={cx("inline-block h-3 w-3 rounded-sm", p.color)} />
                      {label(p)} {duration(m[p.key])}
                    </span>
                  ))}
                  {m.total_seconds !== null && <span className="font-medium">{tr("c.backups.verify.totaal", { duration: duration(m.total_seconds) })}</span>}
                </div>
              </>
            )}
            {run.timeline.length > 0 && (
              <ol className="space-y-1 text-sm">
                {run.timeline.map((e, i) => (
                  <li key={i} className="grid grid-cols-[5.5rem_1fr] gap-2">
                    <span className="text-right text-slate-500 tabular-nums">+{duration(e.t_ms / 1000)}</span>
                    <span>{e.text}</span>
                  </li>
                ))}
              </ol>
            )}
          </div>
        </Card>
      )}
      {run.checks.length > 0 && (
        <Card title={tr("c.backups.verify.controles")}>
          <Checks checks={run.checks} />
          {deepProblem(run) && (
            <div className="mt-4">
              <DeepHelp run={run} />
            </div>
          )}
        </Card>
      )}
      <SandboxDetails run={run} isAdmin={isAdmin} />
    </>
  );
}

function SandboxDetails({ run, isAdmin }: { run: TestRun; isAdmin: boolean }) {
  const cleanup = useCleanupSandbox();
  const b = run.backup!;
  const m = b.measurements;
  const s = b.sandbox;
  const isolation = run.checks.find((c) => c.name === "Isolatie");
  if (!s && m.sandbox_vmid === 0) {
    if (!run.result) return null;
    return (
      <Card title={tr("c.backups.verify.sandbox")}>
        <p className="text-sm text-slate-500">{tr("c.backups.verify.er_is_geen_sandbox_vm")}</p>
      </Card>
    );
  }
  const st = s ? sandboxStates[s.state] : null;
  const destroyedAt = s?.destroyed_at ?? m.destroyed_at;
  const canClean = isAdmin && s && !s.running && (s.state === "present" || s.state === "destroy_failed" || s.state === "reserved");
  return (
    <Card
      title={
        <span className="flex flex-wrap items-center justify-between gap-2">
          <span>{tr("c.backups.verify.sandbox")}</span>
          {canClean && (
            <Button variant="secondary" disabled={cleanup.isPending} onClick={() => cleanup.mutate(s.id)}>
              {cleanup.isPending ? tr("c.backups.verify.opruimen") : tr("c.backups.verify.nu_opruimen")}
            </Button>
          )}
        </span>
      }
    >
      {cleanup.error && (
        <div className="mb-3">
          <Alert>{cleanup.error.message}</Alert>
        </div>
      )}
      <dl className={dlClass}>
        <dt className={dtClass}>VMID</dt>
        <dd className="tabular-nums">{s?.vmid ?? m.sandbox_vmid}</dd>
        <dt className={dtClass}>{tr("c.backups.verify.host")}</dt>
        <dd>{s?.host || m.host || "–"}</dd>
        <dt className={dtClass}>{tr("c.backups.verify.storage")}</dt>
        <dd>{s?.storage || m.storage || "–"}</dd>
        <dt className={dtClass}>{tr("c.backups.verify.isolatie")}</dt>
        <dd>{isolation ? isolation.detail : <span className="text-slate-500">{tr("c.backups.verify.nog_niet_geisoleerd")}</span>}</dd>
        {st && (
          <>
            <dt className={dtClass}>{tr("common.stand")}</dt>
            <dd className="flex flex-wrap items-center gap-2">
              <Badge tone={st.tone}>{st.label}</Badge>
              {s?.error && <span className="text-red-700 dark:text-red-300">{s.error}</span>}
            </dd>
          </>
        )}
        <dt className={dtClass}>{tr("c.backups.verify.verwijderd_om")}</dt>
        <dd>{destroyedAt ? timeFmt.format(new Date(destroyedAt)) : <span className="text-slate-500">{tr("common.nog_niet")}</span>}</dd>
      </dl>
    </Card>
  );
}
