"use client";

import Link from "next/link";
import { Suspense, useState } from "react";
import { Empty, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { ActionMenu, DatacenterGate, TypedConfirm, useCallRunner } from "@/components/pve/bits";
import { FormModal } from "@/components/pve/guest/common";
import { Alert, Badge, Button, Card, Field, Input, PageHeader, Select } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import { guestHref, guestLabel, usePerNode, usePveGet, type Datacenter, type PveResource, type ReplicationJob, type ReplicationState } from "@/lib/pve";
import { tr, fmtLocale } from "@/lib/tr";

// Replicatie van Proxmox (fase 26 M4): ZFS-schijven van een gast op een
// schema naar een andere host kopiëren, zodat HA of een verhuizing daar met
// bijna verse data kan starten.

export default function ReplicationPage() {
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.proxmox.replicatie.replicatie")}
        description={tr("p.proxmox.replicatie.kopieer_de_schijven_van_een")}
      />
      <Suspense>
        <DatacenterGate>
          {(dc) => (dc.standalone ? <Alert kind="info">{tr("p.proxmox.replicatie.replicatie_kan_alleen_tussen_hosts")}</Alert> : <ReplicationView key={dc.id} dc={dc} />)}
        </DatacenterGate>
      </Suspense>
    </div>
  );
}

const when = (t?: number) => (t ? new Date(t * 1000).toLocaleString(fmtLocale(), { dateStyle: "short", timeStyle: "short" }) : "–");

function ReplicationView({ dc }: { dc: Datacenter }) {
  const isAdmin = useIsAdmin();
  const nodes = dc.hosts.map((h) => h.pve_node);
  const jobs = usePveGet<ReplicationJob[]>(dc.id, "/cluster/replication", { refetch: 30_000 });
  const guests = usePveGet<PveResource[]>(dc.id, "/cluster/resources", { params: { type: "vm" }, refetch: 30_000 });
  const states = usePerNode<ReplicationState[]>(dc.id, nodes, "replication", 30_000);
  const { run, pending, banner } = useCallRunner(dc.id);
  const [dialog, setDialog] = useState<{ kind: "add" } | { kind: "edit"; j: ReplicationJob } | { kind: "delete"; j: ReplicationJob } | null>(null);
  const close = () => setDialog(null);

  const byVMID = new Map((guests.data ?? []).map((g) => [g.vmid, g]));
  const stateOf = new Map(states.flatMap((s) => (s.data ?? []).map((x) => [x.id, x] as const)));
  const nodeErrors = states.filter((s) => s.error);
  const list = [...(jobs.data ?? [])].sort((a, b) => a.guest - b.guest || a.id.localeCompare(b.id));

  const toggle = (j: ReplicationJob) => void run({ method: "set", path: `/cluster/replication/${j.id}`, params: j.disable ? { delete: "disable" } : { disable: "1" } });
  const now = (j: ReplicationJob) => {
    const src = stateOf.get(j.id)?.source ?? j.source ?? byVMID.get(j.guest)?.node;
    if (src) void run({ method: "create", path: `/nodes/${src}/replication/${j.id}/schedule_now` });
  };

  return (
    <div className="space-y-6">
      {banner}
      {nodeErrors.length > 0 && <Alert kind="info">{tr("p.proxmox.replicatie.status_niet_te_lezen_van", { nodeErrors: nodeErrors.map((n) => `${n.node} (${n.error})`).join(", ") })}</Alert>}
      <Card
        title={
          <span className="flex items-center justify-between gap-2">
            <span>{tr("p.proxmox.replicatie.replicatiejobs")}</span>
            {isAdmin && (
              <Button variant="secondary" disabled={pending} onClick={() => setDialog({ kind: "add" })}>
                {tr("p.proxmox.replicatie.job_toevoegen")}</Button>
            )}
          </span>
        }
      >
        <QueryState q={jobs}>
          {list.length === 0 ? (
            <Empty>{tr("p.proxmox.replicatie.nog_geen_replicatie_voeg_een")}</Empty>
          ) : (
            <div className="relative -mx-4 overflow-x-auto sm:mx-0">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>{tr("common.gast")}</th>
                    <th className={thClass}>{tr("common.naar")}</th>
                    <th className={thClass}>{tr("common.schema")}</th>
                    <th className={thClass}>{tr("common.laatste")}</th>
                    <th className={thClass}>{tr("common.volgende")}</th>
                    <th className={thClass}>{tr("common.status")}</th>
                    <th className={`${thClass} relative`}>
                      <span className="sr-only">{tr("common.acties")}</span>
                    </th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {list.map((j) => {
                    const g = byVMID.get(j.guest);
                    const s = stateOf.get(j.id);
                    const failed = (s?.fail_count ?? 0) > 0 || !!s?.error;
                    return (
                      <tr key={j.id}>
                        <td className={tdClass}>
                          {g ? (
                            <Link href={guestHref(dc.id, { node: g.node, type: g.type, vmid: g.vmid })} className="font-medium hover:underline">
                              {guestLabel(g.type)} {g.vmid} {g.name}
                            </Link>
                          ) : (
                            <span>{j.guest}</span>
                          )}
                          <span className="block font-mono text-xs text-slate-500">{j.id}</span>
                          {j.comment && <span className="block text-xs text-slate-500">{j.comment}</span>}
                        </td>
                        <td className={tdClass}>{j.target}</td>
                        <td className={tdClass + " font-mono text-xs"}>
                          {j.schedule ?? "*/15"}
                          {j.rate ? <span className="block font-sans text-slate-500">{tr("p.proxmox.replicatie.max_mb_s", { rate: j.rate })}</span> : null}
                        </td>
                        <td className={tdClass + " whitespace-nowrap"}>
                          {when(s?.last_sync)}
                          {s?.duration ? <span className="block text-xs text-slate-500">{Math.round(s.duration)} s</span> : null}
                        </td>
                        <td className={tdClass + " whitespace-nowrap"}>{j.disable ? "–" : when(s?.next_sync)}</td>
                        <td className={tdClass}>
                          {j.disable ? (
                            <Badge tone="slate">{tr("common.uit")}</Badge>
                          ) : failed ? (
                            <>
                              <Badge tone="red">{s?.fail_count ? tr("p.proxmox.replicatie.mislukt", { fail_count: s.fail_count }) : tr("common.fout_2")}</Badge>
                              {s?.error && <span className="block max-w-xs text-xs text-red-700 dark:text-red-300">{s.error}</span>}
                            </>
                          ) : s?.last_sync ? (
                            <Badge tone="green">{tr("common.in_orde_2")}</Badge>
                          ) : (
                            <Badge tone="amber">{tr("p.proxmox.replicatie.nog_niet_gelopen")}</Badge>
                          )}
                        </td>
                        <td className={tdClass + " text-right"}>
                          {isAdmin && (
                            <ActionMenu
                              disabled={pending}
                              items={[
                                ...(j.disable ? [] : [{ label: tr("p.proxmox.replicatie.nu_synchroniseren"), onClick: () => now(j) }]),
                                { label: tr("common.wijzigen"), onClick: () => setDialog({ kind: "edit", j }) },
                                { label: j.disable ? tr("common.aanzetten") : tr("common.uitzetten"), onClick: () => toggle(j) },
                                { label: tr("common.verwijderen_3"), onClick: () => setDialog({ kind: "delete", j }), danger: true },
                              ]}
                            />
                          )}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
        </QueryState>
      </Card>

      {dialog?.kind === "add" && <JobDialog guests={(guests.data ?? []).filter((g) => !g.template)} jobs={jobs.data ?? []} nodes={nodes} run={run} pending={pending} onClose={close} />}
      {dialog?.kind === "edit" && <JobDialog edit={dialog.j} guests={[]} jobs={[]} nodes={nodes} run={run} pending={pending} onClose={close} />}
      {dialog?.kind === "delete" && (
        <TypedConfirm
          title={tr("p.proxmox.replicatie.replicatie_verwijderen", { id: dialog.j.id })}
          expect={dialog.j.id}
          confirmLabel={tr("common.verwijderen")}
          pending={pending}
          onClose={close}
          onConfirm={() => void run({ method: "delete", path: `/cluster/replication/${dialog.j.id}` }).then((ok) => ok && close())}
        >
          <p className="text-sm">
            {tr("p.proxmox.replicatie.proxmox_stopt_met_kopieren_naar", { target: dialog.j.target })}</p>
        </TypedConfirm>
      )}
    </div>
  );
}

type Runner = ReturnType<typeof useCallRunner>["run"];

// nextJobID kiest het eerste vrije volgnummer per gast: <vmid>-<n>.
function nextJobID(vmid: number, jobs: ReplicationJob[]) {
  for (let n = 0; n < 1000; n++) if (!jobs.some((j) => j.id === `${vmid}-${n}`)) return `${vmid}-${n}`;
  return `${vmid}-0`;
}

function JobDialog({
  edit,
  guests,
  jobs,
  nodes,
  run,
  pending,
  onClose,
}: {
  edit?: ReplicationJob;
  guests: PveResource[];
  jobs: ReplicationJob[];
  nodes: string[];
  run: Runner;
  pending: boolean;
  onClose: () => void;
}) {
  const [vmid, setVmid] = useState(String(guests[0]?.vmid ?? ""));
  const guest = guests.find((g) => String(g.vmid) === vmid);
  const targets = nodes.filter((n) => n !== guest?.node && !jobs.some((j) => String(j.guest) === vmid && j.target === n));
  const [target, setTarget] = useState("");
  const [schedule, setSchedule] = useState(edit?.schedule ?? "*/15");
  const [rate, setRate] = useState(edit?.rate ? String(edit.rate) : "");
  const [comment, setComment] = useState(edit?.comment ?? "");
  const tgt = target && targets.includes(target) ? target : (targets[0] ?? "");
  const error = !edit && !guest ? tr("p.proxmox.replicatie.kies_een_gast") : !edit && !tgt ? tr("p.proxmox.replicatie.deze_gast_repliceert_al_naar") : rate && !/^\d+(\.\d+)?$/.test(rate) ? tr("p.proxmox.replicatie.snelheid_is_een_getal_in") : !schedule.trim() ? tr("p.proxmox.replicatie.geef_een_schema") : null;
  const submit = () => {
    const p: Record<string, string> = { schedule: schedule.trim() };
    if (rate) p.rate = rate;
    if (comment) p.comment = comment;
    const call = edit
      ? { method: "set" as const, path: `/cluster/replication/${edit.id}`, params: { ...p, ...(!rate && edit.rate ? { delete: "rate" } : {}) } }
      : { method: "create" as const, path: "/cluster/replication", params: { ...p, id: nextJobID(Number(vmid), jobs), type: "local", target: tgt } };
    void run(call).then((ok) => ok && onClose());
  };
  return (
    <FormModal title={edit ? tr("p.proxmox.replicatie.replicatie_2", { id: edit.id }) : tr("p.proxmox.replicatie.replicatie_toevoegen")} onClose={onClose} onSubmit={submit} submitLabel={tr("common.opslaan")} disabled={pending} error={error}>
      {!edit && (
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={tr("common.gast")} htmlFor="rep-g">
            <Select id="rep-g" value={vmid} onChange={(e) => setVmid(e.target.value)}>
              {guests.map((g) => (
                <option key={g.id} value={g.vmid}>
                  {guestLabel(g.type)} {g.vmid} {g.name} {" "}{tr("p.proxmox.replicatie.op", { node: g.node })}</option>
              ))}
            </Select>
          </Field>
          <Field label={tr("common.naar_host")} htmlFor="rep-t">
            <Select id="rep-t" value={tgt} onChange={(e) => setTarget(e.target.value)}>
              {targets.map((n) => (
                <option key={n}>{n}</option>
              ))}
            </Select>
          </Field>
        </div>
      )}
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("common.schema")} htmlFor="rep-s" hint={tr("p.proxmox.replicatie.proxmox_kalender_15_is_elk")}>
          <Input id="rep-s" value={schedule} onChange={(e) => setSchedule(e.target.value)} className="font-mono" />
        </Field>
        <Field label={tr("p.proxmox.replicatie.maximale_snelheid_mb_s")} htmlFor="rep-r" hint={tr("p.proxmox.replicatie.leeg_is_onbeperkt")}>
          <Input id="rep-r" inputMode="decimal" value={rate} onChange={(e) => setRate(e.target.value)} />
        </Field>
      </div>
      <Field label={tr("common.opmerking")} htmlFor="rep-c">
        <Input id="rep-c" value={comment} onChange={(e) => setComment(e.target.value)} />
      </Field>
      {!edit && <p className="text-xs text-slate-500">{tr("p.proxmox.replicatie.alle_schijven_van_de_gast")}</p>}
    </FormModal>
  );
}
