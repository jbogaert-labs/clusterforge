"use client";

import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { askConfirm } from "@/components/Confirm";
import type { useCallRunner } from "@/components/pve/bits";
import { FormModal } from "@/components/pve/guest/common";
import { Alert, Field, Input, Select } from "@/components/ui";
import { backupStores, type PveBackupJob, type PveResource } from "@/lib/pve";
import { call } from "@/lib/replace";
import { tr, fmtLocale } from "@/lib/tr";

// Testronde 30/11, punt 14: back-up-overlap. Twee nodes van hetzelfde
// cluster op verschillende Proxmox-hosts die tegelijk een back-up krijgen,
// staan tegelijk onder druk of (stop/pauze) tegelijk stil. Deze kaart toont
// wat ClusterForge de laatste week zag en wat de jobs nu plannen; "Clusterleden
// gespreid plannen" maakt per node een eigen job op een ander uur en haalt
// die nodes uit de bestaande jobs, na één bevestiging. Volgt
// internal/httpapi/backup_overlap.go.

type Overlap = { cluster_id: string; cluster_name: string; environment: string; nodes: [string, string]; count: number; last: string };
type Member = { hostname: string; connection_id: string; vmid: number; pve_node: string };
type PlanCluster = { id: string; name: string; environment: string; members: Member[] };
type Plan = { overlaps: Overlap[]; clusters: PlanCluster[]; window_minutes: number };

const timeFmt = new Intl.DateTimeFormat(fmtLocale(), { weekday: "short", hour: "2-digit", minute: "2-digit" });

export function useBackupPlan() {
  return useQuery({ queryKey: ["backup-plan"], queryFn: () => call<Plan>("GET", "/backup-plan"), staleTime: 60_000 });
}

// hereMembers: de leden die als gast in dit datacenter staan.
function hereMembers(c: PlanCluster, res: PveResource[]) {
  return c.members.filter((m) => res.some((r) => (r.type === "lxc" || r.type === "qemu") && r.vmid === m.vmid && r.node === m.pve_node));
}

// inJob zegt of een job deze gast meeneemt.
function inJob(j: PveBackupJob, vmid: number, node: string) {
  if (j.enabled === 0 || (j.node && j.node !== node)) return false;
  const list = (s?: string) => (s ?? "").split(",").filter(Boolean);
  if (j.all) return !list(j.exclude).includes(String(vmid));
  return list(j.vmid).includes(String(vmid));
}

const norm = (s?: string) => (s ?? "").trim().replace(/^0(\d):/, "$1:");

// plannedOverlaps: clusters waarvan twee leden op verschillende hosts in
// jobs met hetzelfde schema zitten.
function plannedOverlaps(clusters: PlanCluster[], res: PveResource[], jobs: PveBackupJob[]) {
  const out: string[] = [];
  for (const c of clusters) {
    const bySchedule = new Map<string, Member[]>();
    for (const m of hereMembers(c, res)) {
      for (const j of jobs) {
        if (!inJob(j, m.vmid, m.pve_node)) continue;
        const k = norm(j.schedule);
        const l = bySchedule.get(k) ?? [];
        if (!l.includes(m)) l.push(m);
        bySchedule.set(k, l);
      }
    }
    for (const [sched, ms] of bySchedule) {
      if (new Set(ms.map((m) => m.pve_node)).size > 1) out.push(`${c.name}: ${ms.map((m) => m.hostname).join(", ")} om ${sched || "?"}`);
    }
  }
  return out;
}

export function BackupOverlapAlert({ res, jobs }: { res: PveResource[]; jobs: PveBackupJob[] }) {
  const plan = useBackupPlan();
  if (!plan.data) return null;
  const here = plan.data.clusters.filter((c) => hereMembers(c, res).length > 1);
  const names = new Set(here.map((c) => c.id));
  const seen = plan.data.overlaps.filter((o) => names.has(o.cluster_id));
  const planned = plannedOverlaps(here, res, jobs);
  if (seen.length === 0 && planned.length === 0) return null;
  return (
    <Alert kind="error">
      <p className="font-medium">{tr("c.pve.backupspread.clusterleden_krijgen_tegelijk_een_back")}</p>
      {planned.length > 0 && <p>{tr("c.pve.backupspread.volgens_de_jobs", { planned: planned.join("; ") })}</p>}
      {seen.length > 0 && (
        <p>
          {tr("c.pve.backupspread.deze_week_gezien_binnen_minuten", { window_minutes: plan.data.window_minutes })}{" "}
          {seen.map((o) => `${o.cluster_name}: ${o.nodes.join(tr("c.pve.backupspread.en"))} (${o.count}×, ${tr("common.f.laatst", { v: timeFmt.format(new Date(o.last)) })})`).join("; ")}.
        </p>
      )}
      <p className="mt-1 text-sm">{tr("c.pve.backupspread.spreid_ze_met_clusterleden_gespreid")}</p>
    </Alert>
  );
}

const pad = (n: number) => String(n).padStart(2, "0");
function addMinutes(hhmm: string, min: number) {
  const [h, m] = hhmm.split(":").map(Number);
  const t = (((h * 60 + m + min) % 1440) + 1440) % 1440;
  return `${pad(Math.floor(t / 60))}:${pad(t % 60)}`;
}

export function SpreadDialog({
  res,
  jobs,
  run,
  pending,
  onClose,
}: {
  res: PveResource[];
  jobs: PveBackupJob[];
  run: ReturnType<typeof useCallRunner>["run"];
  pending: boolean;
  onClose: () => void;
}) {
  const plan = useBackupPlan();
  const clusters = (plan.data?.clusters ?? []).filter((c) => hereMembers(c, res).length > 1);
  const stores = backupStores(res);
  const [clusterId, setClusterId] = useState("");
  const [storage, setStorage] = useState((stores.find((s) => s.shared) ?? stores[0])?.storage ?? "");
  const [start, setStart] = useState("01:00");
  const [gap, setGap] = useState(60);
  const [mode, setMode] = useState("snapshot");
  const c = clusters.find((x) => x.id === clusterId) ?? clusters[0];
  const members = c ? hereMembers(c, res).sort((a, b) => a.hostname.localeCompare(b.hostname)) : [];
  const steps = members.map((m, i) => ({ m, at: addMinutes(start, i * gap) }));
  // Bestaande jobs die deze leden nu meenemen: alle-jobs krijgen ze bij
  // exclude, lijst-jobs verliezen ze; een lijst die leeg zou worden, blijft
  // zoals hij is (zet die zelf uit).
  const changes: { job: PveBackupJob; params: Record<string, string>; text: string }[] = [];
  const untouched: string[] = [];
  for (const j of jobs) {
    const hit = members.filter((m) => inJob(j, m.vmid, m.pve_node));
    if (hit.length === 0) continue;
    const ids = hit.map((m) => String(m.vmid));
    const label = j.comment || j.id;
    if (j.all) {
      const ex = [...new Set([...(j.exclude ?? "").split(",").filter(Boolean), ...ids])];
      changes.push({ job: j, params: { exclude: ex.join(",") }, text: tr("c.pve.backupspread.overslaan", { label, v: hit.map((m) => m.hostname).join(", ") }) });
    } else if (j.vmid) {
      const left = j.vmid.split(",").filter((v) => v && !ids.includes(v));
      if (left.length === 0) untouched.push(tr("c.pve.backupspread.bevat_alleen_deze_nodes_zet", { label }));
      else changes.push({ job: j, params: { vmid: left.join(",") }, text: tr("c.pve.backupspread.eruit", { label, v: hit.map((m) => m.hostname).join(", ") }) });
    } else untouched.push(tr("c.pve.backupspread.neemt_een_pool_mee_haal", { label }));
  }
  const error = !c
    ? tr("c.pve.backupspread.geen_cluster_met_twee_of")
    : !/^\d{1,2}:\d{2}$/.test(start)
      ? tr("c.pve.backupspread.geef_een_begintijd_zoals_01")
      : !storage
        ? tr("c.pve.backupspread.kies_een_storage")
        : gap < 15 || gap > 360
          ? tr("c.pve.backupspread.de_tussentijd_ligt_tussen_15")
          : null;
  const submit = async () => {
    if (!c) return;
    const ok = await askConfirm(tr("c.pve.backupspread.back_ups_van_spreiden_over", { name: c.name, count: steps.length }), {
      title: tr("c.pve.backupspread.clusterleden_gespreid_plannen"),
      confirmLabel: tr("c.pve.backupspread.plannen"),
      what: (
        <>
          <span className="block">{tr("c.pve.backupspread.nieuwe_jobs")}{" "}{steps.map((s) => tr("c.pve.backupspread.om", { hostname: s.m.hostname, at: s.at })).join(", ")} {" "}{tr("c.pve.backupspread.naar", { storage, mode })}</span>
          {changes.length > 0 && <span className="block">{tr("c.pve.backupspread.aanpassen", { changes: changes.map((x) => x.text).join("; ") })}</span>}
          {untouched.length > 0 && <span className="block">{tr("c.pve.backupspread.niet_aangepast", { untouched: untouched.join("; ") })}</span>}
        </>
      ),
      undo: tr("c.pve.backupspread.ja_de_nieuwe_jobs_kun"),
    });
    if (!ok) return;
    for (const s of steps) {
      const p: Record<string, string> = {
        schedule: s.at,
        storage,
        mode,
        vmid: String(s.m.vmid),
        enabled: "1",
        comment: `ClusterForge ${c.name} ${s.m.hostname}`,
        "notes-template": "{{guestname}}",
        "prune-backups": "keep-daily=7,keep-weekly=4,keep-monthly=3",
      };
      if (!/pbs/.test(stores.find((x) => x.storage === storage)?.type ?? "")) p.compress = "zstd";
      if (!(await run({ method: "create", path: "/cluster/backup", params: p }))) return;
    }
    for (const x of changes) {
      if (!(await run({ method: "set", path: `/cluster/backup/${x.job.id}`, params: x.params }))) return;
    }
    onClose();
  };
  return (
    <FormModal title={tr("c.pve.backupspread.clusterleden_gespreid_plannen")} onClose={onClose} onSubmit={() => void submit()} submitLabel={tr("c.pve.backupspread.plannen_2")} disabled={pending || !plan.data} error={error} wide>
      <p className="text-sm text-slate-500">
        {tr("c.pve.backupspread.elke_node_van_het_cluster")}</p>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("common.cluster")} htmlFor="sp-c">
          <Select id="sp-c" value={c?.id ?? ""} onChange={(e) => setClusterId(e.target.value)}>
            {clusters.map((x) => (
              <option key={x.id} value={x.id}>
                {x.name}
                {x.environment === "prod" ? " (prod)" : ""}
              </option>
            ))}
          </Select>
        </Field>
        <Field label={tr("common.naar")} htmlFor="sp-st">
          <Select id="sp-st" value={storage} onChange={(e) => setStorage(e.target.value)}>
            {stores.map((s) => (
              <option key={`${s.node}/${s.storage}`} value={s.storage}>
                {s.storage}
                {s.type ? ` (${s.type})` : ""}
                {s.shared ? "" : tr("c.pve.backupspread.alleen_op", { node: s.node })}
              </option>
            ))}
          </Select>
        </Field>
        <Field label={tr("c.pve.backupspread.eerste_om")} htmlFor="sp-s">
          <Input id="sp-s" value={start} onChange={(e) => setStart(e.target.value)} />
        </Field>
        <Field label={tr("c.pve.backupspread.tussentijd_minuten")} htmlFor="sp-i">
          <Input id="sp-i" inputMode="numeric" value={String(gap)} onChange={(e) => setGap(Number(e.target.value) || 0)} />
        </Field>
        <Field label={tr("common.modus")} htmlFor="sp-m">
          <Select id="sp-m" value={mode} onChange={(e) => setMode(e.target.value)}>
            <option value="snapshot">{tr("c.pve.backupspread.snapshot_blijft_draaien")}</option>
            <option value="suspend">{tr("common.pauzeren")}</option>
            <option value="stop">{tr("common.stoppen")}</option>
          </Select>
        </Field>
      </div>
      {steps.length > 0 && (
        <ul className="list-disc pl-5 text-sm">
          {steps.map((s) => (
            <li key={s.m.vmid}>
              {tr("c.pve.backupspread.op", { at: s.at, hostname: s.m.hostname, vmid: s.m.vmid, pve_node: s.m.pve_node })}</li>
          ))}
          {changes.map((x) => (
            <li key={x.job.id}>{tr("c.pve.backupspread.aanpassen_2", { text: x.text })}</li>
          ))}
          {untouched.map((t) => (
            <li key={t}>{tr("c.pve.backupspread.niet_aangepast_2", { v: t })}</li>
          ))}
        </ul>
      )}
    </FormModal>
  );
}
