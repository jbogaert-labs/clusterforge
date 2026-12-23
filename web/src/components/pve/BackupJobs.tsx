"use client";

import Link from "next/link";
import { useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { Empty, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { when } from "@/components/pve/Backups";
import { ActionMenu, useCallRunner } from "@/components/pve/bits";
import { BackupOverlapAlert, SpreadDialog } from "@/components/pve/BackupSpread";
import { Check, FormModal } from "@/components/pve/guest/common";
import { Alert, Badge, Button, Card, Field, Input, Select } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import { backupStores, guestHref, guestLabel, parseProps, usePveGet, type Datacenter, type PveBackupJob, type PveResource } from "@/lib/pve";
import { tr } from "@/lib/tr";

// Back-upjobs van het datacenter (/cluster/backup) en welke gasten geen
// back-up krijgen (fase 26 M3).

const keepKeys = [
  { key: "keep-last", label: tr("common.laatste") },
  { key: "keep-daily", label: tr("c.pve.backupjobs.dagen") },
  { key: "keep-weekly", label: tr("c.pve.backupjobs.weken") },
  { key: "keep-monthly", label: tr("c.pve.backupjobs.maanden") },
] as const;

function retention(v: PveBackupJob["prune-backups"]): Record<string, string> {
  if (!v) return {};
  if (typeof v === "string") return parseProps(v);
  return Object.fromEntries(Object.entries(v).map(([k, x]) => [k, String(x)]));
}

function retentionText(v: PveBackupJob["prune-backups"]) {
  const r = retention(v);
  if (r["keep-all"] === "1") return tr("c.pve.backupjobs.alles_bewaren");
  const parts = keepKeys.filter((k) => r[k.key]).map((k) => `${r[k.key]} ${k.label.toLowerCase()}`);
  return parts.length ? parts.join(", ") : tr("c.pve.backupjobs.zoals_de_storage");
}

const scheduleHelp: Record<string, string> = {
  daily: tr("c.pve.backupjobs.dagelijks"),
  weekly: tr("c.pve.backupjobs.wekelijks"),
  monthly: tr("c.pve.backupjobs.de_eerste_van_de_maand"),
  hourly: tr("c.pve.backupjobs.elk_uur"),
};

function scheduleText(s?: string) {
  if (!s) return "–";
  if (scheduleHelp[s]) return scheduleHelp[s];
  if (/^\d{1,2}:\d{2}$/.test(s)) return tr("c.pve.backupjobs.elke_dag_om", { s });
  return s;
}

export function BackupJobs({ dc, res }: { dc: Datacenter; res: PveResource[] }) {
  const isAdmin = useIsAdmin();
  const jobs = usePveGet<PveBackupJob[]>(dc.id, "/cluster/backup", { refetch: 30_000 });
  const missing = usePveGet<{ vmid: number; name?: string; type: string }[]>(dc.id, "/cluster/backup-info/not-backed-up", { refetch: 60_000 });
  const { run, pending, banner } = useCallRunner(dc.id);
  const [edit, setEdit] = useState<PveBackupJob | "new" | null>(null);
  const [spread, setSpread] = useState(false);
  const guests = res.filter((r) => r.type === "qemu" || r.type === "lxc");

  const runNow = async (j: PveBackupJob) => {
    if (!(await askConfirm(tr("c.pve.backupjobs.back_upjob_nu_uitvoeren", { comment: j.comment || j.id })))) return;
    const ids = (j.vmid ?? "").split(",").filter(Boolean);
    for (const h of dc.hosts.filter((x) => x.online)) {
      if (j.node && j.node !== h.pve_node) continue;
      const p: Record<string, string> = {};
      for (const k of ["storage", "mode", "compress", "notes-template", "pool"] as const) if (j[k]) p[k] = String(j[k]);
      const r = retention(j["prune-backups"]);
      if (Object.keys(r).length) p["prune-backups"] = Object.entries(r).map(([k, v]) => `${k}=${v}`).join(",");
      if (j.all) {
        p.all = "1";
        if (j.exclude) p.exclude = j.exclude;
      } else if (!j.pool) {
        const here = ids.filter((id) => guests.some((g) => String(g.vmid) === id && g.node === h.pve_node));
        if (here.length === 0) continue;
        p.vmid = here.join(",");
      }
      await run({ method: "create", path: `/nodes/${h.pve_node}/vzdump`, params: p });
    }
  };

  const toggle = (j: PveBackupJob) => void run({ method: "set", path: `/cluster/backup/${j.id}`, params: { enabled: j.enabled === 0 ? "1" : "0" } });
  const remove = async (j: PveBackupJob) => {
    if (!(await askConfirm(tr("c.pve.backupjobs.back_upjob_verwijderen_bestaande_back", { comment: j.comment || j.id })))) return;
    void run({ method: "delete", path: `/cluster/backup/${j.id}` });
  };

  return (
    <div className="space-y-6">
      {banner}
      <BackupOverlapAlert res={res} jobs={jobs.data ?? []} />
      {(missing.data ?? []).length > 0 && (
        <Alert kind="info">
          {tr("c.pve.backupjobs.geen_back_upjob_voor")}{" "}
          {missing.data!.map((g, i) => {
            const r = guests.find((x) => x.vmid === g.vmid);
            return (
              <span key={g.vmid}>
                {i > 0 && ", "}
                {r ? (
                  <Link href={guestHref(dc.id, { node: r.node, type: r.type, vmid: r.vmid })} className="underline">
                    {g.name ?? g.vmid}
                  </Link>
                ) : (
                  (g.name ?? g.vmid)
                )}
              </span>
            );
          })}
          .
        </Alert>
      )}
      <Card
        title={
          <span className="flex items-center justify-between gap-2">
            <span>{tr("c.pve.backupjobs.back_upjobs")}</span>
            {isAdmin && (
              <span className="flex flex-wrap gap-2">
                <Button variant="secondary" disabled={pending} onClick={() => setSpread(true)}>
                  {tr("c.pve.backupjobs.clusterleden_gespreid_plannen")}</Button>
                <Button variant="secondary" disabled={pending} onClick={() => setEdit("new")}>
                  {tr("c.pve.backupjobs.job_toevoegen")}</Button>
              </span>
            )}
          </span>
        }
      >
        <QueryState q={jobs}>
          {(jobs.data ?? []).length === 0 ? (
            <Empty>{tr("c.pve.backupjobs.nog_geen_back_upjobs")}</Empty>
          ) : (
            <div className="relative -mx-4 overflow-x-auto sm:mx-0">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>{tr("common.job")}</th>
                    <th className={thClass}>{tr("common.wanneer")}</th>
                    <th className={thClass}>{tr("common.wat")}</th>
                    <th className={thClass}>{tr("common.naar")}</th>
                    <th className={thClass}>{tr("common.bewaren_2")}</th>
                    <th className={thClass}>{tr("common.volgende")}</th>
                    <th className={`${thClass} relative`}>
                      <span className="sr-only">{tr("common.acties")}</span>
                    </th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {jobs.data!.map((j) => (
                    <tr key={j.id}>
                      <td className={tdClass}>
                        <span className="font-medium">{j.comment || j.id}</span>{" "}
                        {j.enabled === 0 && <Badge tone="amber">{tr("common.uit")}</Badge>}
                        <span className="block text-xs text-slate-500">{j.mode ?? tr("c.pve.backupjobs.snapshot")}</span>
                      </td>
                      <td className={tdClass}>{scheduleText(j.schedule)}</td>
                      <td className={tdClass + " text-sm"}>
                        {j.all ? (j.exclude ? tr("c.pve.backupjobs.alles_behalve", { v: j.exclude }) : tr("c.pve.backupjobs.alles")) : j.pool ? `pool ${j.pool}` : (j.vmid ?? "").split(",").join(", ")}
                        {j.node && <span className="block text-xs text-slate-500">{tr("c.pve.backupjobs.alleen_op", { node: j.node })}</span>}
                      </td>
                      <td className={tdClass}>{j.storage ?? "–"}</td>
                      <td className={tdClass + " text-xs"}>{retentionText(j["prune-backups"])}</td>
                      <td className={tdClass + " whitespace-nowrap text-xs"}>{j.enabled === 0 ? "–" : when(j["next-run"])}</td>
                      <td className={tdClass + " text-right"}>
                        {isAdmin && (
                          <ActionMenu
                            disabled={pending}
                            items={[
                              { label: tr("common.nu_uitvoeren"), onClick: () => void runNow(j) },
                              { label: tr("common.wijzigen"), onClick: () => setEdit(j) },
                              { label: j.enabled === 0 ? tr("common.aanzetten") : tr("common.uitzetten"), onClick: () => toggle(j) },
                              { label: tr("common.verwijderen"), onClick: () => void remove(j), danger: true },
                            ]}
                          />
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </QueryState>
      </Card>
      {spread && <SpreadDialog res={res} jobs={jobs.data ?? []} run={run} pending={pending} onClose={() => setSpread(false)} />}
      {edit && <JobDialog res={res} job={edit === "new" ? null : edit} run={run} pending={pending} onClose={() => setEdit(null)} />}
    </div>
  );
}

function JobDialog({ res, job, run, pending, onClose }: { res: PveResource[]; job: PveBackupJob | null; run: ReturnType<typeof useCallRunner>["run"]; pending: boolean; onClose: () => void }) {
  const stores = backupStores(res);
  const guests = res.filter((r) => (r.type === "qemu" || r.type === "lxc") && !r.template).sort((a, b) => (a.vmid ?? 0) - (b.vmid ?? 0));
  const r = retention(job?.["prune-backups"]);
  const [comment, setComment] = useState(job?.comment ?? "");
  const [schedule, setSchedule] = useState(job?.schedule ?? "02:00");
  const [storage, setStorage] = useState(job?.storage ?? (stores.find((s) => s.shared) ?? stores[0])?.storage ?? "");
  const [sel, setSel] = useState<"all" | "some">(job && !job.all ? "some" : "all");
  const [ids, setIds] = useState<Set<string>>(new Set((job?.all ? job?.exclude : job?.vmid)?.split(",").filter(Boolean) ?? []));
  const [mode, setMode] = useState(job?.mode ?? "snapshot");
  const [keep, setKeep] = useState<Record<string, string>>(job ? r : { "keep-daily": "7", "keep-weekly": "4", "keep-monthly": "3" });
  const [notes, setNotes] = useState(job?.["notes-template"] ?? "{{guestname}}");
  const [enabled, setEnabled] = useState(job ? job.enabled !== 0 : true);
  const pbs = /pbs/.test(stores.find((s) => s.storage === storage)?.type ?? "");
  const toggle = (id: string) =>
    setIds((s) => {
      const n = new Set(s);
      if (n.has(id)) n.delete(id);
      else n.add(id);
      return n;
    });
  const error = !/^[\w :.,/*-]{1,64}$/.test(schedule.trim())
    ? tr("c.pve.backupjobs.geef_een_tijd_02_00")
    : !storage
      ? tr("c.pve.backupjobs.kies_een_storage")
      : sel === "some" && ids.size === 0
        ? tr("c.pve.backupjobs.kies_minstens_een_gast")
        : Object.values(keep).some((v) => v && !/^\d+$/.test(v))
          ? tr("c.pve.backupjobs.bewaren_is_een_aantal")
          : null;
  const submit = () => {
    const p: Record<string, string> = { schedule: schedule.trim(), storage, mode, enabled: enabled ? "1" : "0", "notes-template": notes };
    if (comment.trim()) p.comment = comment.trim();
    if (!pbs) p.compress = "zstd";
    const prune = Object.entries(keep).filter(([, v]) => v && v !== "0").map(([k, v]) => `${k}=${v}`);
    p["prune-backups"] = prune.length ? prune.join(",") : "keep-all=1";
    const del: string[] = [];
    if (sel === "all") {
      p.all = "1";
      if (ids.size) p.exclude = [...ids].join(",");
      else if (job?.exclude) del.push("exclude");
      if (job?.vmid) del.push("vmid");
    } else {
      p.vmid = [...ids].join(",");
      if (job?.all) p.all = "0";
      if (job?.exclude) del.push("exclude");
    }
    if (job && !comment.trim() && job.comment) del.push("comment");
    if (job && del.length) p.delete = del.join(",");
    const call = job ? { method: "set" as const, path: `/cluster/backup/${job.id}`, params: p } : { method: "create" as const, path: "/cluster/backup", params: p };
    void run(call).then((ok) => ok && onClose());
  };
  return (
    <FormModal title={job ? tr("c.pve.backupjobs.back_upjob", { comment: job.comment || job.id }) : tr("c.pve.backupjobs.nieuwe_back_upjob")} onClose={onClose} onSubmit={submit} submitLabel={tr("common.opslaan")} disabled={pending} error={error} wide>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("common.naam")} htmlFor="bj-c">
          <Input id="bj-c" value={comment} onChange={(e) => setComment(e.target.value)} placeholder={tr("c.pve.backupjobs.nachtelijk_naar_pbs")} />
        </Field>
        <Field label={tr("common.wanneer")} htmlFor="bj-s" hint={tr("c.pve.backupjobs.n02_00_elke_dag_sat")}>
          <Input id="bj-s" value={schedule} onChange={(e) => setSchedule(e.target.value)} />
        </Field>
        <Field label={tr("common.naar")} htmlFor="bj-st">
          <Select id="bj-st" value={storage} onChange={(e) => setStorage(e.target.value)}>
            {stores.map((s) => (
              <option key={`${s.node}/${s.storage}`} value={s.storage}>
                {s.storage}
                {s.type ? ` (${s.type})` : ""}
                {s.shared ? "" : tr("c.pve.backupjobs.alleen_op_2", { node: s.node })}
              </option>
            ))}
          </Select>
        </Field>
        <Field label={tr("common.modus")} htmlFor="bj-m">
          <Select id="bj-m" value={mode} onChange={(e) => setMode(e.target.value)}>
            <option value="snapshot">{tr("c.pve.backupjobs.snapshot_blijft_draaien")}</option>
            <option value="suspend">{tr("common.pauzeren")}</option>
            <option value="stop">{tr("common.stoppen")}</option>
          </Select>
        </Field>
      </div>
      <fieldset className="space-y-2">
        <legend className="text-sm font-medium">{tr("c.pve.backupjobs.welke_gasten")}</legend>
        <div className="flex flex-wrap gap-4 text-sm">
          <label className="flex items-center gap-2">
            <input type="radio" name="bj-sel" checked={sel === "all"} onChange={() => setSel("all")} /> {" "}{tr("c.pve.backupjobs.alle_ook_nieuwe")}</label>
          <label className="flex items-center gap-2">
            <input type="radio" name="bj-sel" checked={sel === "some"} onChange={() => setSel("some")} /> {" "}{tr("c.pve.backupjobs.alleen_deze")}</label>
        </div>
        <p className="text-xs text-slate-500">{sel === "all" ? tr("c.pve.backupjobs.aangevinkt_overslaan") : tr("c.pve.backupjobs.aangevinkt_meenemen")}</p>
        <div className="grid max-h-48 gap-1 overflow-y-auto rounded border border-slate-200 p-2 text-sm sm:grid-cols-2 dark:border-slate-800">
          {guests.map((g) => (
            <label key={g.vmid} className="flex items-center gap-2">
              <input type="checkbox" checked={ids.has(String(g.vmid))} onChange={() => toggle(String(g.vmid))} />
              <span className="truncate">
                {guestLabel(g.type)} {g.vmid} {g.name}
              </span>
            </label>
          ))}
        </div>
      </fieldset>
      <fieldset>
        <legend className="mb-1 text-sm font-medium">{tr("common.bewaren_2")}</legend>
        <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
          {keepKeys.map((k) => (
            <Field key={k.key} label={k.label} htmlFor={`bj-${k.key}`}>
              <Input id={`bj-${k.key}`} inputMode="numeric" value={keep[k.key] ?? ""} onChange={(e) => setKeep({ ...keep, [k.key]: e.target.value })} />
            </Field>
          ))}
        </div>
        <p className="mt-1 text-xs text-slate-500">{tr("c.pve.backupjobs.alles_leeg_alles_bewaren_beschermde")}</p>
      </fieldset>
      <Field label={tr("c.pve.backupjobs.notitie_bij_elke_back_up")} htmlFor="bj-n" hint="{{guestname}}, {{vmid}}, {{node}}, {{cluster}}">
        <Input id="bj-n" value={notes} onChange={(e) => setNotes(e.target.value)} />
      </Field>
      <Check id="bj-en" checked={enabled} onChange={setEnabled}>
        {tr("common.aan")}</Check>
    </FormModal>
  );
}
