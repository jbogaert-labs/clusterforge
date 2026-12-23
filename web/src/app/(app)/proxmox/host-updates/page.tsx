"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import { Suspense, useState } from "react";
import { Empty, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { DatacenterGate, TypedConfirm, useCallRunner } from "@/components/pve/bits";
import { Check } from "@/components/pve/guest/common";
import { Alert, Badge, Button, Card, Field, PageHeader, Select } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import { jobStatuses, useJobs } from "@/lib/proxmox";
import {
  guestLabel,
  hostUpdatePlan,
  startHostUpdate,
  usePerNode,
  usePveOverview,
  type AptPackage,
  type Datacenter,
  type GuestType,
  type HostUpdateInput,
  type HostUpdatePlan,
} from "@/lib/pve";
import { tr, fmtLocale } from "@/lib/tr";

// Proxmox-hosts één voor één bijwerken (fase 26 M4): onderhoudsmodus aan,
// gasten weg, apt full-upgrade, herstarten als het moet, wachten, gasten
// terug. Het plan is vooraf te bekijken.

export default function HostUpdatesPage() {
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.proxmox.host_updates.host_updates")}
        description={tr("p.proxmox.host_updates.werk_proxmox_hosts_een_voor")}
      />
      <Suspense>
        <DatacenterGate>{(dc) => <HostUpdatesView key={dc.id} dc={dc} />}</DatacenterGate>
      </Suspense>
    </div>
  );
}

function HostUpdatesView({ dc }: { dc: Datacenter }) {
  const isAdmin = useIsAdmin();
  const router = useRouter();
  const nodes = dc.hosts.map((h) => h.pve_node);
  const overview = usePveOverview(dc.id);
  const apt = usePerNode<AptPackage[]>(dc.id, nodes, "apt/update", 300_000);
  const { run, pending, banner } = useCallRunner(dc.id);
  const [order, setOrder] = useState<string[]>([]);
  const [open, setOpen] = useState<string | null>(null);
  const [reboot, setReboot] = useState<HostUpdateInput["reboot"]>("needed");
  const [stuck, setStuck] = useState(false);
  const [plan, setPlan] = useState<HostUpdatePlan | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [confirm, setConfirm] = useState(false);

  const ver = new Map(dc.hosts.map((h) => [h.pve_node, h.version]));
  const info = new Map((overview.data?.nodes ?? []).map((n) => [n.name, n]));
  const input: HostUpdateInput = { hosts: order, reboot, shutdown_stuck: stuck };
  const toggle = (n: string) => {
    setPlan(null);
    setOrder((o) => (o.includes(n) ? o.filter((x) => x !== n) : [...o, n]));
  };
  const showPlan = async () => {
    setBusy(true);
    setError(null);
    try {
      setPlan(await hostUpdatePlan(dc.id, input));
    } catch (e) {
      setPlan(null);
      setError(e instanceof Error ? e.message : tr("p.proxmox.host_updates.plan_maken_mislukt"));
    } finally {
      setBusy(false);
    }
  };
  const start = async (typed: string) => {
    setBusy(true);
    setError(null);
    try {
      const job = await startHostUpdate(dc.id, { ...input, confirm: typed });
      router.push(`/taken/detail?id=${job.id}`);
    } catch (e) {
      setConfirm(false);
      setError(e instanceof Error ? e.message : tr("common.starten_mislukt"));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="space-y-6">
      {banner}
      {error && <Alert kind="error">{error}</Alert>}
      <Card title={tr("common.hosts")}>
        <QueryState q={overview}>
          <div className="relative -mx-4 overflow-x-auto sm:mx-0">
            <table className={tableClass}>
              <thead>
                <tr>
                  <th className={`${thClass} relative`}>
                    <span className="sr-only">{tr("common.kiezen")}</span>
                  </th>
                  <th className={thClass}>{tr("common.host")}</th>
                  <th className={thClass}>{tr("common.updates")}</th>
                  <th className={thClass}>{tr("p.proxmox.host_updates.herstart")}</th>
                  <th className={`${thClass} relative`}>
                    <span className="sr-only">{tr("common.acties")}</span>
                  </th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {apt.map((a) => {
                  const n = info.get(a.node);
                  const pos = order.indexOf(a.node);
                  const pkgs = a.data ?? [];
                  const pve = pkgs.filter((p) => /^(pve-|proxmox-|qemu-server|lxc-pve|corosync|libpve)/.test(p.Package));
                  return (
                    <tr key={a.node} className="align-top">
                      <td className={tdClass}>
                        {isAdmin && <input type="checkbox" aria-label={tr("common.f.bijwerken", { name: a.node })} checked={pos >= 0} disabled={!n?.online} onChange={() => toggle(a.node)} />}
                      </td>
                      <td className={tdClass}>
                        <span className="font-medium">{a.node}</span>
                        {pos >= 0 && (
                          <span className="ml-2">
                            <Badge tone="blue">{pos + 1}e</Badge>
                          </span>
                        )}
                        {!n?.online && <span className="block text-xs text-red-700 dark:text-red-300">{tr("common.offline")}</span>}
                        {ver.get(a.node) && <span className="block text-xs text-slate-500">PVE {ver.get(a.node)}</span>}
                      </td>
                      <td className={tdClass}>
                        {a.loading ? (
                          <span className="text-slate-500">{tr("p.proxmox.host_updates.laden")}</span>
                        ) : a.error ? (
                          <span className="text-xs text-red-700 dark:text-red-300">{a.error}</span>
                        ) : pkgs.length === 0 ? (
                          <Badge tone="green">{tr("common.bijgewerkt_2")}</Badge>
                        ) : (
                          <>
                            <button type="button" className="text-left hover:underline" onClick={() => setOpen(open === a.node ? null : a.node)}>
                              <Badge tone="amber">{tr("p.proxmox.host_updates.pakketten", { count: pkgs.length })}</Badge>
                              {pve.length > 0 && <span className="ml-2 text-xs text-slate-500">{tr("p.proxmox.host_updates.waarvan_van_proxmox", { count: pve.length })}</span>}
                            </button>
                            {open === a.node && (
                              <ul className="mt-2 max-h-64 space-y-0.5 overflow-y-auto font-mono text-xs">
                                {pkgs.map((p) => (
                                  <li key={p.Package}>
                                    {p.Package} <span className="text-slate-500">{p.OldVersion ? `${p.OldVersion} → ` : ""}{p.Version}</span>
                                  </li>
                                ))}
                              </ul>
                            )}
                          </>
                        )}
                      </td>
                      <td className={tdClass}>
                        {n?.reboot_required ? (
                          <span title={(n.reboot_reasons ?? []).join(", ")}>
                            <Badge tone="amber">{tr("p.proxmox.host_updates.nodig")}</Badge>
                          </span>
                        ) : (
                          <span className="text-slate-500">–</span>
                        )}
                      </td>
                      <td className={tdClass + " text-right"}>
                        {isAdmin && n?.online && (
                          <Button variant="secondary" disabled={pending} onClick={() => void run({ method: "create", path: `/nodes/${a.node}/apt/update` })}>
                            {tr("p.proxmox.host_updates.lijst_vernieuwen")}</Button>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        </QueryState>
        <p className="mt-3 text-xs text-slate-500">
          {tr("p.proxmox.host_updates.de_volgorde_is_de_volgorde")}</p>
      </Card>

      {isAdmin && (
        <Card title={tr("p.proxmox.host_updates.ronde_starten")}>
          <div className="space-y-4">
            <div className="grid gap-3 sm:grid-cols-2">
              <Field label={tr("common.herstarten")} htmlFor="hu-reboot">
                <Select id="hu-reboot" value={reboot} onChange={(e) => (setPlan(null), setReboot(e.target.value as HostUpdateInput["reboot"]))}>
                  <option value="needed">{tr("p.proxmox.host_updates.alleen_als_het_nodig_is")}</option>
                  <option value="always">{tr("common.altijd")}</option>
                  <option value="never">{tr("p.proxmox.host_updates.nooit_ik_herstart_later_zelf")}</option>
                </Select>
              </Field>
            </div>
            <Check id="hu-stuck" checked={stuck} onChange={(v) => (setPlan(null), setStuck(v))}>
              {tr("p.proxmox.host_updates.gasten_die_niet_kunnen_verhuizen")}</Check>
            <div className="flex flex-wrap gap-2">
              <Button variant="secondary" disabled={busy || order.length === 0} onClick={() => void showPlan()}>
                {tr("p.proxmox.host_updates.plan_bekijken")}</Button>
              <Button disabled={busy || order.length === 0 || !plan} onClick={() => setConfirm(true)}>
                {tr("p.proxmox.host_updates.bijwerken_starten")}</Button>
            </div>
            {order.length === 0 && <p className="text-sm text-slate-500">{tr("p.proxmox.host_updates.vink_hierboven_de_hosts_aan")}</p>}
            {order.length > 0 && !plan && <p className="text-sm text-slate-500">{tr("p.proxmox.host_updates.bekijk_eerst_het_plan_daarna")}</p>}
            {plan && <PlanView plan={plan} />}
          </div>
        </Card>
      )}

      <RecentRounds />

      {confirm && (
        <TypedConfirm title={tr("p.proxmox.host_updates.titel")} expect={dc.name} confirmLabel={tr("common.starten")} pending={busy} onConfirm={(t) => void start(t)} onClose={() => setConfirm(false)}>
          <p className="text-sm">
            {tr("p.proxmox.host_updates.clusterforge_werkt_na_elkaar_bij", { order: order.join(", ") })}{" "}{reboot === "never" ? tr("p.proxmox.host_updates.de_host_herstart_niet") : reboot === "always" ? tr("p.proxmox.host_updates.daarna_herstart_de_host") : tr("p.proxmox.host_updates.daarna_herstart_de_host_als")}.
          </p>
        </TypedConfirm>
      )}
    </div>
  );
}

function PlanView({ plan }: { plan: HostUpdatePlan }) {
  const ty = (t: string) => guestLabel(t as GuestType);
  return (
    <div className="space-y-3">
      {plan.plan.hosts.map((h, i) => (
        <div key={h.host} className="rounded-md border border-slate-200 p-3 text-sm dark:border-slate-700">
          <p className="font-medium">
            {i + 1}. {h.host}
          </p>
          {!h.moves?.length && !h.stops?.length && !h.ha?.length && <p className="text-slate-500">{tr("p.proxmox.host_updates.geen_gasten_die_draaien_meteen")}</p>}
          {!!h.moves?.length && (
            <ul className="mt-1 space-y-0.5">
              {h.moves.map((g) => (
                <li key={g.vmid}>
                  {tr("p.proxmox.host_updates.verhuist_naar", { ty: ty(g.type), vmid: g.vmid, name: g.name })}{" "}{g.target} {" "}{tr("p.proxmox.host_updates.en_komt_daarna_terug")}</li>
              ))}
            </ul>
          )}
          {!!h.ha?.length && <p className="mt-1">{tr("p.proxmox.host_updates.onder_ha_proxmox_verhuist_ze", { ha: h.ha.join(", ") })}</p>}
          {!!h.stops?.length && (
            <ul className="mt-1 space-y-0.5 text-amber-800 dark:text-amber-300">
              {h.stops.map((g) => (
                <li key={g.vmid}>
                  {tr("p.proxmox.host_updates.kan_niet_verhuizen_en_ligt", { ty: ty(g.type), vmid: g.vmid, name: g.name })}</li>
              ))}
            </ul>
          )}
        </div>
      ))}
      {plan.lines.length > 0 && (
        <details className="text-xs text-slate-500">
          <summary className="cursor-pointer">{tr("common.details")}</summary>
          <ul className="mt-1 space-y-0.5">
            {plan.lines.map((l, i) => (
              <li key={i}>{l}</li>
            ))}
          </ul>
        </details>
      )}
    </div>
  );
}

function RecentRounds() {
  const jobs = useJobs({ limit: 200 });
  const rounds = (jobs.data ?? []).filter((j) => (j.title.startsWith("Proxmox-hosts bijwerken") || j.title.startsWith("Update Proxmox hosts"))).slice(0, 10);
  return (
    <Card title={tr("p.proxmox.host_updates.laatste_rondes")}>
      <QueryState q={jobs}>
        {rounds.length === 0 ? (
          <Empty>{tr("p.proxmox.host_updates.nog_geen_rondes")}</Empty>
        ) : (
          <ul className="divide-y divide-slate-100 text-sm dark:divide-slate-800">
            {rounds.map((j) => (
              <li key={j.id} className="flex items-center justify-between gap-2 py-2">
                <span>
                  <Link href={`/taken/detail?id=${j.id}`} className="hover:underline">
                    {j.title.replace(/^Proxmox-hosts bijwerken: /, "")}
                  </Link>
                  <span className="block text-xs text-slate-500">{new Date(j.created_at).toLocaleString(fmtLocale(), { dateStyle: "short", timeStyle: "short" })}</span>
                  {j.error && <span className="block text-xs text-red-700 dark:text-red-300">{j.error}</span>}
                </span>
                <Badge tone={jobStatuses[j.status].tone}>{jobStatuses[j.status].label}</Badge>
              </li>
            ))}
          </ul>
        )}
      </QueryState>
    </Card>
  );
}
