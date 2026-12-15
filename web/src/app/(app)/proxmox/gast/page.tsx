"use client";

import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { Suspense, useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { formatBytes, QueryState } from "@/components/inventory/bits";
import { DatacenterGate, Meter, TypedConfirm, uptime, useCallRunner } from "@/components/pve/bits";
import { CloneDialog, MigrateDialog } from "@/components/pve/guest/Move";
import { CloudInitTab, HardwareTab, OptionsTab } from "@/components/pve/guest/Config";
import { PassthroughTab } from "@/components/pve/guest/Passthrough";
import { SnapshotsTab } from "@/components/pve/guest/Snapshots";
import { PveTaskTable } from "@/components/pve/Tasks";
import { BackupList } from "@/components/pve/Backups";
import { TagChips, useTagColors } from "@/components/pve/TagChips";
import { Tabs } from "@/components/Tabs";
import { Alert, Badge, Button, Card, PageHeader } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import { consoleHref, guestLabel, guestPath, pct, pveHostAction, splitTags, usePveGet, type Datacenter, type GuestConfig, type GuestType, type PveResource, type PveTask } from "@/lib/pve";
import { vmStatusInfo } from "@/lib/proxmox";
import { tr } from "@/lib/tr";

export default function GuestPage() {
  return (
    <Suspense>
      <DatacenterGate>{(dc) => <GuestInner dc={dc} />}</DatacenterGate>
    </Suspense>
  );
}

export type GuestStatus = {
  status: string;
  qmpstatus?: string;
  name?: string;
  cpu?: number;
  cpus?: number;
  mem?: number;
  maxmem?: number;
  disk?: number;
  maxdisk?: number;
  netin?: number;
  netout?: number;
  diskread?: number;
  diskwrite?: number;
  uptime?: number;
  lock?: string;
  agent?: number;
  ha?: { managed?: number; state?: string; group?: string };
  template?: number | string;
};

export type GuestCtx = {
  dc: Datacenter;
  node: string;
  type: GuestType;
  vmid: number;
  path: string;
  config: GuestConfig;
  status?: GuestStatus;
  running: boolean;
  isAdmin: boolean;
  run: ReturnType<typeof useCallRunner>["run"];
  pending: boolean;
};

type Tab = "overview" | "hardware" | "cloudinit" | "options" | "snapshots" | "backups" | "passthrough" | "tasks";

function GuestInner({ dc }: { dc: Datacenter }) {
  const sp = useSearchParams();
  const node = sp.get("node") ?? "";
  const type = (sp.get("type") === "lxc" ? "lxc" : "qemu") as GuestType;
  const vmid = Number(sp.get("vmid") ?? 0);
  const path = guestPath(node, type, vmid);
  const config = usePveGet<GuestConfig>(dc.id, path + "/config", { refetch: 10_000, enabled: vmid > 0 });
  const status = usePveGet<GuestStatus>(dc.id, path + "/status/current", { refetch: 5_000, enabled: vmid > 0 });
  const isAdmin = useIsAdmin();
  const { run, pending, banner } = useCallRunner(dc.id);
  const tabKeys: Tab[] = ["overview", "hardware", "cloudinit", "options", "snapshots", "backups", "passthrough", "tasks"];
  const [tab, setTab] = useState<Tab>(tabKeys.find((t) => t === sp.get("tab")) ?? "overview");
  const [dialog, setDialog] = useState<"migrate" | "clone" | "template" | "destroy" | "stop" | null>(null);
  const [destroyMsg, setDestroyMsg] = useState<string | null>(null);
  const colors = useTagColors(dc.id);

  if (!node || !vmid) return <Alert>{tr("p.proxmox.gast.geen_gast_opgegeven")}</Alert>;
  const cfg = config.data ?? {};
  const st = status.data;
  const running = st?.status === "running";
  const template = cfg.template === 1 || cfg.template === "1";
  const name = String(cfg.name ?? cfg.hostname ?? st?.name ?? "");
  const hasCloudInit = type === "qemu" && Object.values(cfg).some((v) => String(v).includes("cloudinit"));
  const ctx: GuestCtx = { dc, node, type, vmid, path, config: cfg, status: st, running, isAdmin, run, pending };
  const hostAgent = dc.hosts.find((h) => h.pve_node === node);

  const power = async (cmd: string, ask?: string) => {
    if (ask && !(await askConfirm(ask))) return;
    void run({ method: "create", path: `${path}/status/${cmd}` });
  };

  const tabs = [
    { key: "overview" as const, label: tr("common.overzicht") },
    { key: "hardware" as const, label: tr("common.hardware") },
    ...(hasCloudInit ? [{ key: "cloudinit" as const, label: tr("common.cloud_init") }] : []),
    { key: "options" as const, label: tr("common.opties") },
    { key: "snapshots" as const, label: tr("common.snapshots") },
    { key: "backups" as const, label: tr("common.back_ups") },
    { key: "passthrough" as const, label: tr("p.proxmox.gast.passthrough") },
    { key: "tasks" as const, label: tr("common.taken") },
  ];

  return (
    <div className="space-y-6">
      <div className="text-sm">
        <Link href={`/proxmox/gasten?dc=${encodeURIComponent(dc.id)}`} className="text-slate-500 hover:underline">
          {tr("p.proxmox.gast.gasten")}</Link>
      </div>
      <PageHeader
        title={
          <span className="flex flex-wrap items-center gap-2">
            {guestLabel(type)} {vmid} {name && <span>{name}</span>}
            {template ? <Badge tone="blue">{tr("common.template")}</Badge> : st && <Badge tone={vmStatusInfo(st.qmpstatus === "paused" ? "paused" : st.status).tone}>{vmStatusInfo(st.qmpstatus === "paused" ? "paused" : st.status).label}</Badge>}
            {st?.lock && <Badge tone="amber">{tr("p.proxmox.gast.slot", { lock: st.lock })}</Badge>}
          </span>
        }
        description={tr("p.proxmox.gast.op_node", { node }) + (st?.ha?.managed ? tr("p.proxmox.gast.onder_ha", { state: st.ha.state }) : "")}
        actions={
          isAdmin && !template ? (
            <div className="flex flex-wrap gap-2">
              {!running ? (
                <Button disabled={pending} onClick={() => void power("start")}>
                  {tr("common.starten")}</Button>
              ) : (
                <>
                  <Button onClick={() => window.open(consoleHref(dc.id, { node, kind: type === "lxc" ? "ct" : "vnc", vmid }), "_blank")}>{tr("p.proxmox.gast.console")}</Button>
                  {type === "qemu" && "serial0" in cfg && (
                    <Button variant="secondary" onClick={() => window.open(consoleHref(dc.id, { node, kind: "serial", vmid }), "_blank")}>
                      {tr("p.proxmox.gast.seriele_console")}</Button>
                  )}
                  <Button variant="secondary" disabled={pending} onClick={() => void power("shutdown", tr("common.f.netjes_afsluiten_vraag", { name: name || vmid }))}>
                    {tr("common.afsluiten")}</Button>
                  <Button variant="secondary" disabled={pending} onClick={() => void power("reboot", tr("common.f.herstarten_vraag", { name: name || vmid }))}>
                    {tr("common.herstarten")}</Button>
                  {type === "qemu" &&
                    (st?.qmpstatus === "paused" ? (
                      <Button variant="secondary" disabled={pending} onClick={() => void power("resume")}>
                        {tr("common.hervatten")}</Button>
                    ) : (
                      <Button variant="secondary" disabled={pending} onClick={() => void power("suspend", tr("common.f.pauzeren_vraag", { name: name || vmid }))}>
                        {tr("common.pauzeren")}</Button>
                    ))}
                  <Button variant="secondary-danger" disabled={pending} onClick={() => setDialog("stop")}>
                    {tr("common.hard_uitzetten")}</Button>
                </>
              )}
              <Button variant="secondary" disabled={pending} onClick={() => setDialog("migrate")}>
                {tr("common.verhuizen")}</Button>
              <Button variant="secondary" disabled={pending} onClick={() => setDialog("clone")}>
                {tr("p.proxmox.gast.klonen")}</Button>
              {!running && (
                <Button variant="secondary" disabled={pending} onClick={() => setDialog("template")}>
                  {tr("p.proxmox.gast.naar_template")}</Button>
              )}
              {!running && (
                <Button variant="secondary-danger" disabled={pending || !hostAgent} title={hostAgent ? undefined : tr("p.proxmox.gast.geen_agent_op_deze_host")} onClick={() => setDialog("destroy")}>
                  {tr("common.verwijderen")}</Button>
              )}
            </div>
          ) : isAdmin && template ? (
            <div className="flex gap-2">
              <Button disabled={pending} onClick={() => setDialog("clone")}>
                {tr("p.proxmox.gast.klonen")}</Button>
              <Button variant="secondary-danger" disabled={pending || !hostAgent} onClick={() => setDialog("destroy")}>
                {tr("common.verwijderen")}</Button>
            </div>
          ) : undefined
        }
      />
      {banner}
      {destroyMsg && <Alert kind={destroyMsg.startsWith(tr("common.taak_2")) ? "success" : "error"}>{destroyMsg}</Alert>}
      {st?.lock && isAdmin && (
        <Alert kind="info">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <span>
              {tr("p.proxmox.gast.proxmox_heeft_een_slot_op", { lock: st.lock })}</span>
            <Button
              variant="secondary"
              disabled={pending || !hostAgent}
              title={hostAgent ? undefined : tr("p.proxmox.gast.geen_agent_op_deze_host")}
              onClick={async () => {
                if (!hostAgent) return;
                if (!(await askConfirm(tr("p.proxmox.gast.slot_van_vrijgeven_doe_dit", { lock: st.lock, name: name || vmid })))) return;
                try {
                  const j = await pveHostAction(hostAgent.node_id, { op: { action: "unlock", type, vmid } });
                  setDestroyMsg(tr("common.taak_gestart_2", { title: j.title }));
                } catch (e) {
                  setDestroyMsg(e instanceof Error ? e.message : tr("common.mislukt_2"));
                }
              }}
            >
              {tr("p.proxmox.gast.slot_vrijgeven")}</Button>
          </div>
        </Alert>
      )}
      <QueryState q={config}>
        <Tabs tabs={tabs} value={tab} onChange={setTab} label={tr("p.proxmox.gast.onderdelen_van_de_gast")} />
        {tab === "overview" && <Overview ctx={ctx} colors={colors} />}
        {tab === "hardware" && <HardwareTab ctx={ctx} />}
        {tab === "cloudinit" && <CloudInitTab ctx={ctx} />}
        {tab === "options" && <OptionsTab ctx={ctx} />}
        {tab === "snapshots" && <SnapshotsTab ctx={ctx} />}
        {tab === "backups" && <GuestBackups dc={dc} vmid={vmid} />}
        {tab === "passthrough" && <PassthroughTab ctx={ctx} />}
        {tab === "tasks" && <GuestTasks ctx={ctx} />}
      </QueryState>
      {dialog === "migrate" && <MigrateDialog ctx={ctx} onClose={() => setDialog(null)} />}
      {dialog === "clone" && <CloneDialog ctx={ctx} name={name} onClose={() => setDialog(null)} />}
      {dialog === "stop" && (
        <TypedConfirm
          title={tr("common.f.hard_uitzetten", { name: `${guestLabel(type)} ${vmid}` })}
          expect={String(vmid)}
          confirmLabel={tr("common.hard_uitzetten")}
          pending={pending}
          onClose={() => setDialog(null)}
          onConfirm={async () => {
            if (await run({ method: "create", path: `${path}/status/stop` })) setDialog(null);
          }}
        >
          <p>{tr("p.proxmox.gast.dit_is_de_stekker_eruit")}</p>
        </TypedConfirm>
      )}
      {dialog === "template" && (
        <TypedConfirm
          title={tr("p.proxmox.gast.omzetten_naar_template", { guestLabel: guestLabel(type), vmid })}
          expect={String(vmid)}
          confirmLabel={tr("p.proxmox.gast.naar_template")}
          pending={pending}
          onClose={() => setDialog(null)}
          onConfirm={async (typed) => {
            if (await run({ method: "create", path: `${path}/template`, confirm: typed })) setDialog(null);
          }}
        >
          <p>{tr("p.proxmox.gast.een_template_kun_je_niet")}</p>
        </TypedConfirm>
      )}
      {dialog === "destroy" && hostAgent && (
        <TypedConfirm
          title={tr("p.proxmox.gast.verwijderen", { v: guestLabel(type), vmid })}
          expect={name || String(vmid)}
          confirmLabel={tr("common.definitief_verwijderen")}
          onClose={() => setDialog(null)}
          onConfirm={async (typed) => {
            try {
              const j = await pveHostAction(hostAgent.node_id, { op: { action: "destroy", type, vmid }, confirm: typed });
              setDestroyMsg(tr("common.taak_gestart_2", { title: j.title }));
              setDialog(null);
            } catch (e) {
              setDestroyMsg(e instanceof Error ? e.message : tr("common.mislukt_2"));
              setDialog(null);
            }
          }}
        >
          <p>{tr("p.proxmox.gast.de_gast_en_al_zijn")}</p>
        </TypedConfirm>
      )}
    </div>
  );
}

function Stat({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div>
      <div className="text-xs font-medium tracking-wide text-slate-500 uppercase">{label}</div>
      <div className="mt-1 text-sm">{children}</div>
    </div>
  );
}

type AgentIfaces = { result?: { name: string; "ip-addresses"?: { "ip-address": string; prefix: number; "ip-address-type": string }[] }[] };
type CTIfaces = { name: string; inet?: string; inet6?: string }[];

function Overview({ ctx, colors }: { ctx: GuestCtx; colors: Record<string, string> }) {
  const { dc, path, type, config, status: st, running } = ctx;
  const vmAgent = usePveGet<AgentIfaces>(dc.id, path + "/agent/network-get-interfaces", {
    enabled: type === "qemu" && running && String(config.agent ?? "").startsWith("1"),
    refetch: 30_000,
  });
  const ctIfaces = usePveGet<CTIfaces>(dc.id, path + "/interfaces", { enabled: type === "lxc" && running, refetch: 30_000 });
  const pending = usePveGet<{ key: string; value?: unknown; pending?: unknown; delete?: number }[]>(dc.id, path + "/pending", { refetch: 15_000 });
  const ips =
    type === "qemu"
      ? (vmAgent.data?.result ?? [])
          .filter((i) => i.name !== "lo")
          .flatMap((i) => (i["ip-addresses"] ?? []).filter((a) => a["ip-address-type"] === "ipv4").map((a) => `${a["ip-address"]}/${a.prefix} (${i.name})`))
      : (ctIfaces.data ?? []).filter((i) => i.name !== "lo" && i.inet).map((i) => `${i.inet} (${i.name})`);
  const changes = (pending.data ?? []).filter((p) => p.pending !== undefined || p.delete);
  return (
    <div className="space-y-4">
      {changes.length > 0 && running && (
        <Alert kind="info">
          {tr("p.proxmox.gast.wacht_op_een_herstart_van")}{" "}{changes.map((c) => (c.delete ? tr("p.proxmox.gast.weg", { key: c.key }) : c.key)).join(", ")}.{" "}
          {ctx.isAdmin && (
            <button type="button" className="underline" onClick={() => void ctx.run({ method: "create", path: `${path}/status/reboot` })}>
              {tr("p.proxmox.gast.nu_herstarten")}</button>
          )}
        </Alert>
      )}
      <Card>
        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
          <Stat label="CPU">
            {running ? <Meter value={(st?.cpu ?? 0) * 100} warn={80} crit={95} /> : null}
            <span className="text-xs text-slate-500">{st?.cpus ?? config.cores} vCPU</span>
          </Stat>
          <Stat label={tr("common.geheugen")}>
            {running ? <Meter value={pct(st?.mem ?? 0, st?.maxmem ?? 0)} /> : null}
            <span className="text-xs text-slate-500">
              {running ? tr("p.proxmox.gast.van", { v: formatBytes(st?.mem ?? 0) }) : ""}
              {formatBytes(st?.maxmem ?? 0)}
            </span>
          </Stat>
          <Stat label={tr("common.schijf_2")}>
            {type === "lxc" && running && (st?.maxdisk ?? 0) > 0 ? <Meter value={pct(st?.disk ?? 0, st?.maxdisk ?? 0)} /> : null}
            <span className="text-xs text-slate-500">{formatBytes(st?.maxdisk ?? 0)}</span>
          </Stat>
          <Stat label={tr("common.draait")}>{running ? uptime(st?.uptime ?? 0) : "–"}</Stat>
          <Stat label={tr("common.netwerk")}>
            {running ? `↓ ${formatBytes(st?.netin ?? 0)} · ↑ ${formatBytes(st?.netout ?? 0)}` : "–"}
          </Stat>
          <Stat label={tr("common.adressen")}>
            {ips.length > 0 ? (
              ips.map((ip) => (
                <div key={ip} className="font-mono text-xs">
                  {ip}
                </div>
              ))
            ) : (
              <span className="text-xs text-slate-500">{type === "qemu" && running ? tr("p.proxmox.gast.zonder_qemu_guest_agent_onbekend") : "–"}</span>
            )}
          </Stat>
          <Stat label={tr("common.tags")}>
            <TagChips tags={splitTags(String(config.tags ?? ""))} colors={colors} />
            {!config.tags && <span className="text-xs text-slate-500">{tr("p.proxmox.gast.geen_aanpassen_bij_opties")}</span>}
          </Stat>
          <Stat label="HA">{st?.ha?.managed ? `${st.ha.state}${st.ha.group ? ` · ${st.ha.group}` : ""}` : tr("p.proxmox.gast.niet_onder_ha")}</Stat>
        </div>
      </Card>
      {config.description && (
        <Card title={tr("common.beschrijving")}>
          <p className="text-sm whitespace-pre-wrap">{String(config.description)}</p>
        </Card>
      )}
    </div>
  );
}

function GuestTasks({ ctx }: { ctx: GuestCtx }) {
  const tasks = usePveGet<PveTask[]>(ctx.dc.id, `/nodes/${ctx.node}/tasks`, { params: { vmid: String(ctx.vmid), limit: "200" }, refetch: 10_000 });
  return (
    <Card>
      <QueryState q={tasks}>{tasks.data && <PveTaskTable dc={ctx.dc.id} tasks={tasks.data} />}</QueryState>
    </Card>
  );
}

function GuestBackups({ dc, vmid }: { dc: Datacenter; vmid: number }) {
  const res = usePveGet<PveResource[]>(dc.id, "/cluster/resources", { refetch: 30_000 });
  return (
    <QueryState q={res}>
      <BackupList dc={dc} res={res.data ?? []} vmid={vmid} />
    </QueryState>
  );
}
