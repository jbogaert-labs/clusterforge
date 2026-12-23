"use client";

import { DiskHealthSummary } from "@/components/pve/Disks";
import { Tile as Win, TileGrid } from "@/components/Tiles";
import Link from "next/link";
import { Suspense, useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { Empty, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { ActionMenu, DatacenterGate, gb, Meter, TypedConfirm, uptime, useCallRunner } from "@/components/pve/bits";
import { PveTaskTable } from "@/components/pve/Tasks";
import { Alert, Badge, Card, cx, PageHeader } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import { consoleHref, pct, pveHostAction, usePveGet, usePveOverview, type Datacenter, type Overview, type OverviewNode, type PveTask } from "@/lib/pve";
import { useQueryClient } from "@tanstack/react-query";
import { useRouter } from "next/navigation";
import { tr } from "@/lib/tr";

export default function DatacenterPage() {
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.proxmox.datacenter.datacenter")}
        description={tr("p.proxmox.datacenter.het_proxmox_cluster_in_een")}
      />
      <Suspense>
        <DatacenterGate>{(dc) => <DatacenterView key={dc.id} dc={dc} />}</DatacenterGate>
      </Suspense>
    </div>
  );
}

function DatacenterView({ dc }: { dc: Datacenter }) {
  const o = usePveOverview(dc.id);
  return (
    <QueryState q={o}>
      {o.data && (
        <div className="space-y-6">
          <Strip o={o.data} />
          {o.data.warnings.length > 0 && <WarningsCard o={o.data} />}
          <DiskHealthSummary dc={dc} />
          <TileGrid>
            <Win wide>
              <HostsCard dc={dc} o={o.data} />
            </Win>
            <Win>
              <CapacityCard o={o.data} />
            </Win>
            <Win>
              <StorageCard o={o.data} />
            </Win>
            <Win wide>
              <RecentTasks dc={dc} />
            </Win>
          </TileGrid>
          {o.data.errors.length > 0 && (
            <p className="text-xs text-slate-500">{tr("common.niet_gelezen", { errors: o.data.errors.join(" · ") })}</p>
          )}
        </div>
      )}
    </QueryState>
  );
}

function Tile({ label, value, sub, tone }: { label: string; value: string; sub?: string; tone?: "red" | "amber" | "green" }) {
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
      {sub && <div className="mt-0.5 text-xs text-slate-500">{sub}</div>}
    </div>
  );
}

function Strip({ o }: { o: Overview }) {
  const online = o.nodes.filter((n) => n.online).length;
  const crit = o.warnings.filter((w) => w.level === "crit").length;
  return (
    <div className="grid grid-cols-2 gap-3 md:grid-cols-3 xl:grid-cols-6">
      <Tile
        label={tr("p.proxmox.datacenter.quorum")}
        value={o.datacenter.standalone ? tr("p.proxmox.datacenter.losse_host") : o.quorate ? "OK" : tr("common.weg_2")}
        sub={o.datacenter.standalone ? undefined : `${o.name}${o.qdevice ? tr("p.proxmox.datacenter.met_qdevice") : ""}`}
        tone={o.datacenter.standalone ? undefined : o.quorate ? "green" : "red"}
      />
      <Tile label={tr("common.hosts")} value={`${online} / ${o.nodes.length}`} sub="online" tone={online < o.nodes.length ? "red" : undefined} />
      <Tile label={tr("common.gasten")} value={`${o.running} / ${o.vms + o.cts}`} sub={tr("p.proxmox.datacenter.draaien_sub", { vms: o.vms, cts: o.cts })} />
      <Tile
        label={tr("common.geheugen")}
        value={`${pct(o.capacity.mem_used, o.capacity.mem_total)}%`}
        sub={tr("p.proxmox.datacenter.van_in_gebruik", { gb: gb(o.capacity.mem_used, 0), gb2: gb(o.capacity.mem_total, 0) })}
      />
      <Tile
        label="HA"
        value={o.ha.enabled ? `${o.ha.resources}` : tr("common.uit_2")}
        sub={o.ha.enabled ? `resources${o.ha.master ? ` · master ${o.ha.master}` : ""}` : tr("p.proxmox.datacenter.geen_resources")}
        tone={o.ha.problems.length > 0 ? "red" : undefined}
      />
      <Tile
        label={tr("common.aandacht")}
        value={o.warnings.length === 0 ? tr("p.proxmox.datacenter.niets") : String(o.warnings.length)}
        sub={crit > 0 ? tr("common.f.n_ernstig", { count: crit }) : o.warnings.length > 0 ? tr("common.f.waarschuwingen") : tr("common.alles_in_orde")}
        tone={crit > 0 ? "red" : o.warnings.length > 0 ? "amber" : "green"}
      />
    </div>
  );
}

function WarningsCard({ o }: { o: Overview }) {
  return (
    <Card title={tr("common.aandacht_nodig")}>
      <ul className="space-y-1.5 text-sm">
        {o.warnings.map((w) => (
          <li key={w.text} className="flex items-start gap-2">
            <Badge tone={w.level === "crit" ? "red" : "amber"}>{w.level === "crit" ? tr("common.ernstig") : tr("common.let_op")}</Badge>
            <span>{w.text}</span>
          </li>
        ))}
      </ul>
    </Card>
  );
}

type HostDialog = { node: OverviewNode; kind: "reboot" | "shutdown" | "stopall" } | null;

function HostsCard({ dc, o }: { dc: Datacenter; o: Overview }) {
  const isAdmin = useIsAdmin();
  const { run, pending, banner } = useCallRunner(dc.id);
  const [dialog, setDialog] = useState<HostDialog>(null);
  const qc = useQueryClient();
  const router = useRouter();
  const [maintResult, setMaintResult] = useState<{ ok: boolean; text: string } | null>(null);
  const maintenance = async (n: OverviewNode, on: boolean) => {
    const ok = await askConfirm(
      on
        ? tr("p.proxmox.datacenter.in_onderhoudsmodus_zetten_ha_verhuist", { name: n.name })
        : tr("p.proxmox.datacenter.uit_onderhoudsmodus_halen_ha_mag", { name: n.name }),
      { confirmLabel: on ? tr("p.proxmox.datacenter.onderhoud_aan") : tr("p.proxmox.datacenter.onderhoud_uit") },
    );
    if (!ok || !n.agent_node_id) return;
    try {
      const j = await pveHostAction(n.agent_node_id, { op: { action: "maintenance", enable: on } });
      setMaintResult({ ok: true, text: tr("common.taak_gestart_2", { title: j.title }) });
      qc.invalidateQueries({ queryKey: ["jobs"] });
      setTimeout(() => qc.invalidateQueries({ queryKey: ["pve"] }), 5_000);
    } catch (e) {
      setMaintResult({ ok: false, text: e instanceof Error ? e.message : tr("common.mislukt_2") });
    }
  };

  return (
    <Card title={tr("common.hosts")}>
      <div className="space-y-3">
        {banner}
        {maintResult && <Alert kind={maintResult.ok ? "success" : "error"}>{maintResult.text}</Alert>}
        <div className="relative -mx-4 overflow-x-auto sm:mx-0">
          <table className={tableClass}>
            <thead>
              <tr>
                <th className={thClass}>{tr("common.host")}</th>
                <th className={thClass}>CPU</th>
                <th className={thClass}>{tr("common.geheugen")}</th>
                <th className={thClass}>{tr("common.gasten")}</th>
                <th className={cx(thClass, "hidden md:table-cell")}>{tr("common.versie")}</th>
                <th className={cx(thClass, "hidden lg:table-cell")}>{tr("p.proxmox.datacenter.corosync")}</th>
                <th className={`${thClass} relative`}>
                  <span className="sr-only">{tr("common.acties")}</span>
                </th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
              {o.nodes.map((n) => (
                <tr key={n.name}>
                  <td className={tdClass}>
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="font-medium">{n.name}</span>
                      {!n.online ? (
                        <Badge tone="red">{tr("common.offline_2")}</Badge>
                      ) : n.lrm?.includes("maintenance") ? (
                        <Badge tone="amber">{tr("p.proxmox.datacenter.onderhoud")}</Badge>
                      ) : (
                        <Badge tone="green">{tr("common.online")}</Badge>
                      )}
                      {!n.has_agent && <Badge tone="slate">{tr("p.proxmox.datacenter.geen_agent")}</Badge>}
                      {n.reboot_required && (
                        <span title={(n.reboot_reasons ?? []).join("; ")}>
                          <Badge tone="amber">{tr("p.proxmox.datacenter.herstart_nodig")}</Badge>
                        </span>
                      )}
                    </div>
                    <div className="mt-0.5 text-xs text-slate-500">
                      {[n.ip, n.online && `up ${uptime(n.uptime)}`, n.load?.length ? `load ${n.load.join(" ")}` : ""].filter(Boolean).join(" · ")}
                    </div>
                  </td>
                  <td className={cx(tdClass, "min-w-32")}>
                    <Meter value={n.cpu * 100} warn={80} crit={95} label={tr("p.proxmox.datacenter.cpu_van", { name: n.name })} />
                    <div className="mt-0.5 text-xs text-slate-500" title={tr("p.proxmox.datacenter.vcpu_s_van_draaiende_gasten")}>
                      {tr("p.proxmox.datacenter.vcpu_op_threads", { vcpu_running: n.vcpu_running, cores: n.cores })}</div>
                  </td>
                  <td className={cx(tdClass, "min-w-40")}>
                    <Meter value={pct(n.mem, n.maxmem)} label={tr("p.proxmox.datacenter.geheugen_van", { name: n.name })} />
                    <div className="mt-0.5 text-xs text-slate-500">
                      {tr("p.proxmox.datacenter.toegewezen", { gb: gb(n.mem, 0), gb2: gb(n.maxmem, 0) })}{" "}{pct(n.mem_assigned_running, n.maxmem)}%
                    </div>
                  </td>
                  <td className={cx(tdClass, "tabular-nums")}>
                    {n.running} / {n.guests}
                  </td>
                  <td className={cx(tdClass, "hidden text-xs text-slate-500 md:table-cell")}>
                    {n.pve && <div>PVE {n.pve}</div>}
                    {n.kernel && <div className="font-mono">{n.kernel}</div>}
                    {n.cpu_model && <div className="max-w-56 truncate" title={n.cpu_model}>{n.cpu_model}</div>}
                  </td>
                  <td className={cx(tdClass, "hidden text-xs text-slate-500 lg:table-cell")}>
                    {o.datacenter.standalone ? "–" : `${n.votes || 0} stem${n.votes === 1 ? "" : "men"}`}
                    {n.links?.map((l) => (
                      <div key={l} className="font-mono">
                        {l}
                      </div>
                    ))}
                  </td>
                  <td className={cx(tdClass, "text-right")}>
                    {isAdmin && n.online && (
                      <ActionMenu
                        disabled={pending}
                        items={[
                          { label: tr("p.proxmox.datacenter.hardware_en_passthrough"), onClick: () => router.push(`/proxmox/hardware?dc=${encodeURIComponent(dc.id)}&node=${encodeURIComponent(n.name)}`) },
                          ...(n.agent_node_id ? [{ label: tr("p.proxmox.datacenter.shell"), onClick: () => void window.open(consoleHref(dc.id, { node: n.name, kind: "host" }), "_blank") }] : []),
                          ...(n.agent_node_id
                            ? [
                                {
                                  label: n.lrm?.includes("maintenance") ? tr("p.proxmox.datacenter.onderhoudsmodus_uit") : tr("p.proxmox.datacenter.onderhoudsmodus_aan"),
                                  onClick: () => void maintenance(n, !n.lrm?.includes("maintenance")),
                                },
                              ]
                            : []),
                          {
                            label: tr("p.proxmox.datacenter.alle_gasten_starten"),
                            onClick: async () => {
                              if (await askConfirm(tr("p.proxmox.datacenter.alle_gasten_met_starten_bij", { name: n.name })))
                                void run({ method: "create", path: `/nodes/${n.name}/startall` });
                            },
                          },
                          { label: tr("p.proxmox.datacenter.alle_gasten_stoppen"), onClick: () => setDialog({ node: n, kind: "stopall" }), danger: true },
                          { label: tr("p.proxmox.datacenter.herstarten"), onClick: () => setDialog({ node: n, kind: "reboot" }), danger: true },
                          { label: tr("p.proxmox.datacenter.uitzetten"), onClick: () => setDialog({ node: n, kind: "shutdown" }), danger: true },
                        ]}
                      />
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        <p className="text-xs text-slate-500">
          {tr("p.proxmox.datacenter.alle_vm_s_en_ct")}{" "}
          <Link href="/proxmox/gasten" className="underline">
            {tr("common.gasten")}</Link>
          .
        </p>
      </div>
      {dialog && (
        <TypedConfirm
          title={dialog.kind === "reboot" ? tr("common.f.herstarten", { name: dialog.node.name }) : dialog.kind === "shutdown" ? tr("common.f.uitzetten", { name: dialog.node.name }) : tr("p.proxmox.datacenter.alle_gasten_op_stoppen", { name: dialog.node.name })}
          expect={dialog.node.name}
          confirmLabel={dialog.kind === "reboot" ? tr("common.herstarten") : dialog.kind === "shutdown" ? tr("common.uitzetten") : tr("p.proxmox.datacenter.alles_stoppen")}
          pending={pending}
          onClose={() => setDialog(null)}
          onConfirm={async (typed) => {
            const ok =
              dialog.kind === "stopall"
                ? await run({ method: "create", path: `/nodes/${dialog.node.name}/stopall`, confirm: typed })
                : await run({ method: "create", path: `/nodes/${dialog.node.name}/status`, params: { command: dialog.kind }, confirm: typed });
            if (ok) setDialog(null);
          }}
        >
          {dialog.kind === "stopall" ? (
            <p>{tr("p.proxmox.datacenter.alle_draaiende_gasten_op_deze", { running: dialog.node.running })}</p>
          ) : (
            <>
              <p>
                {dialog.node.running > 0
                  ? tr("p.proxmox.datacenter.er_draaien_gasten_op_gasten", { running: dialog.node.running, name: dialog.node.name })
                  : tr("p.proxmox.datacenter.er_draaien_geen_gasten_op", { name: dialog.node.name })}
              </p>
              {!o.datacenter.standalone && o.nodes.filter((x) => x.online).length <= 2 && (
                <p className="text-red-700 dark:text-red-300">{tr("p.proxmox.datacenter.met_deze_host_weg_kan")}</p>
              )}
              <p className="text-slate-500">{tr("p.proxmox.datacenter.zet_de_host_eerst_in")}</p>
            </>
          )}
        </TypedConfirm>
      )}
    </Card>
  );
}

function CapacityCard({ o }: { o: Overview }) {
  const c = o.capacity;
  return (
    <Card title={tr("common.capaciteit")}>
      <div className="space-y-4 text-sm">
        <div>
          <div className="mb-1 flex justify-between text-xs text-slate-500">
            <span>{tr("p.proxmox.datacenter.geheugen_in_gebruik")}</span>
            <span>
              {gb(c.mem_used, 0)} / {gb(c.mem_total, 0)}
            </span>
          </div>
          <Meter value={pct(c.mem_used, c.mem_total)} label={tr("p.proxmox.datacenter.geheugen_in_gebruik")} />
        </div>
        <div>
          <div className="mb-1 flex justify-between text-xs text-slate-500">
            <span>{tr("p.proxmox.datacenter.toegewezen_aan_draaiende_gasten")}</span>
            <span>{gb(c.mem_assigned_running, 0)}</span>
          </div>
          <Meter value={pct(c.mem_assigned_running, c.mem_total)} warn={90} crit={100} label={tr("p.proxmox.datacenter.toegewezen_geheugen")} />
          <div className="mt-1 text-xs text-slate-500">{tr("p.proxmox.datacenter.met_alle_gasten_aan", { gb: gb(c.mem_assigned_all, 0) })}{pct(c.mem_assigned_all, c.mem_total)}%)</div>
        </div>
        <div className="flex justify-between">
          <span className="text-slate-500">{tr("p.proxmox.datacenter.vcpu_s")}</span>
          <span className="tabular-nums">
            {tr("p.proxmox.datacenter.draaiend_totaal_op_threads_1", { vcpu_running: c.vcpu_running, vcpu_all: c.vcpu_all, cores: c.cores, v: c.cores ? (c.vcpu_running / c.cores).toFixed(1) : "–" })}</span>
        </div>
        {!o.datacenter.standalone && (
          <div
            className={cx(
              "rounded-md p-3",
              c.failover ? "bg-emerald-50 text-emerald-800 dark:bg-emerald-950/40 dark:text-emerald-200" : "bg-amber-50 text-amber-900 dark:bg-amber-950/40 dark:text-amber-200",
            )}
          >
            {c.failover
              ? tr("p.proxmox.datacenter.valt_de_grootste_host_uit")
              : tr("p.proxmox.datacenter.valt_uit_dan_is_er", { failover_host: c.failover_host, gb: gb(c.failover_short ?? 0) })}
          </div>
        )}
      </div>
    </Card>
  );
}

function StorageCard({ o }: { o: Overview }) {
  return (
    <Card title={tr("common.storage")}>
      {o.storages.length === 0 ? (
        <Empty>{tr("p.proxmox.datacenter.geen_storage")}</Empty>
      ) : (
        <ul className="space-y-3 text-sm">
          {o.storages.map((s) => (
            <li key={s.name + (s.node ?? "")}>
              <div className="flex flex-wrap items-baseline justify-between gap-2">
                <span className="font-medium">
                  {s.name}
                  <span className="ml-1 text-xs font-normal text-slate-500">
                    {s.type}
                    {s.shared ? tr("common.f.gedeeld_suffix") : s.node ? ` · ${s.node}` : ""}
                  </span>
                </span>
                <span className="text-xs text-slate-500 tabular-nums">
                  {s.total > 0 ? `${gb(s.used, 0)} / ${gb(s.total, 0)}` : s.status}
                </span>
              </div>
              {s.total > 0 && <Meter value={pct(s.used, s.total)} label={tr("p.proxmox.datacenter.storage", { name: s.name })} />}
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}

function RecentTasks({ dc }: { dc: Datacenter }) {
  const tasks = usePveGet<PveTask[]>(dc.id, "/cluster/tasks", { refetch: 10_000 });
  return (
    <Card
      title={
        <div className="flex items-center justify-between gap-2">
          <span>{tr("p.proxmox.datacenter.recente_proxmox_taken")}</span>
          <Link href={`/proxmox/taken?dc=${encodeURIComponent(dc.id)}`} className="text-sm font-normal text-brand-700 hover:underline dark:text-sky-300">
            {tr("p.proxmox.datacenter.alle_taken")}</Link>
        </div>
      }
    >
      <QueryState q={tasks}>{tasks.data && <PveTaskTable dc={dc.id} tasks={[...tasks.data].sort((a, b) => b.starttime - a.starttime).slice(0, 8)} compact />}</QueryState>
    </Card>
  );
}
