"use client";

import { askConfirm } from "@/components/Confirm";
import Link from "next/link";
import { useMemo, useState } from "react";
import { ActionMenu as Menu } from "@/components/pve/bits";
import { JobList } from "@/components/jobs/JobList";
import { HostGroupCard } from "@/components/pve/HostGroupCard";
import { Modal } from "@/components/Modal";
import { ago, Empty, formatBytes, formatDuration, QueryState, Tags, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Alert, Badge, Button, Card, cx, Field, Input, PageHeader, Select, Textarea } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import { percent, useJobs, vmStatusInfo, type Job } from "@/lib/proxmox";
import {
  defaultServerURL,
  pveTypeLabel,
  usePveAction,
  usePveAvailable,
  usePveHosts,
  usePveInventory,
  type PveCreate,
  type PveGuest,
  type PveHost,
  type PveInventory,
  type PveRun,
} from "@/lib/pvehosts";
import { tr } from "@/lib/tr";

type Result = { kind: "success"; job: Job } | { kind: "error"; message: string } | null;
type Submit = (v: { op: PveRun; confirm?: string; server_url?: string }) => Promise<boolean>;

export default function PveHostsPage() {
  const hosts = usePveHosts();
  const isAdmin = useIsAdmin();
  const [picked, setPicked] = useState("");
  const list = hosts.data?.hosts ?? [];
  const current = list.find((h) => h.node_id === picked) ?? list.find((h) => h.online && h.supported) ?? list[0];

  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.proxmox.hosts.proxmox_hosts")}
        description={tr("p.proxmox.hosts.hosts_met_een_clusterforge_agent")}
        actions={
          <Link href="/proxmox" className="text-sm text-brand-700 hover:underline dark:text-brand-300">
            {tr("p.proxmox.hosts.proxmox_koppelingen")}</Link>
        }
      />
      <QueryState q={hosts}>
        {hosts.data && (
          <>
            {hosts.data.missing.length > 0 && (
              <Alert kind="info">
                {tr("p.proxmox.hosts.nog_zonder_agent_installeer_de", { v: hosts.data.missing.map((m) => `${m.pve_node} (${m.connection_name})`).join(", ") })}{" "}
                <Link href="/nodes" className="underline">
                  {tr("common.nodes_agent_installeren")}</Link>{" "}
                {tr("p.proxmox.hosts.als_root_op_de_host")}</Alert>
            )}
            {list.length === 0 ? (
              <Empty>
                {tr("p.proxmox.hosts.nog_geen_proxmox_host_met")}</Empty>
            ) : (
              <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
                {list.map((h) => (
                  <button
                    key={h.node_id}
                    type="button"
                    onClick={() => setPicked(h.node_id)}
                    className={cx(
                      "rounded-lg border p-3 text-left transition",
                      current?.node_id === h.node_id
                        ? "border-brand-500 bg-brand-50 dark:bg-brand-950/30"
                        : "border-slate-200 hover:bg-slate-50 dark:border-slate-800 dark:hover:bg-slate-900",
                    )}
                  >
                    <div className="flex items-center justify-between gap-2">
                      <span className="font-medium">{h.pve_node}</span>
                      {!h.online ? <Badge tone="red">{tr("common.offline_2")}</Badge> : !h.supported ? <Badge tone="amber">{tr("p.proxmox.hosts.agent_te_oud")}</Badge> : <Badge tone="green">{tr("common.klaar")}</Badge>}
                    </div>
                    <div className="mt-1 text-xs text-slate-500">
                      {[h.cluster && `cluster ${h.cluster}`, h.version && `PVE ${h.version}`, h.agent_version && `agent ${h.agent_version}`]
                        .filter(Boolean)
                        .join(" · ")}
                    </div>
                  </button>
                ))}
              </div>
            )}
            {list.length > 0 && <HostGroupCard isAdmin={isAdmin} />}
            {current && <HostDetail key={current.node_id} host={current} hosts={list} isAdmin={isAdmin} protocol={hosts.data.protocol} />}
          </>
        )}
      </QueryState>
    </div>
  );
}

function HostDetail({ host, hosts, isAdmin, protocol }: { host: PveHost; hosts: PveHost[]; isAdmin: boolean; protocol: number }) {
  const ready = host.online && host.supported;
  const inv = usePveInventory(host.node_id, ready);
  const jobs = useJobs({ node_id: host.node_id, limit: 10 });
  const action = usePveAction(host.node_id);
  const [result, setResult] = useState<Result>(null);
  const [creating, setCreating] = useState(false);

  const submit: Submit = async (v) => {
    try {
      const job = await action.mutateAsync(v);
      setResult({ kind: "success", job });
      return true;
    } catch (e) {
      setResult({ kind: "error", message: e instanceof Error ? e.message : tr("p.proxmox.hosts.actie_mislukt") });
      return false;
    }
  };

  if (!host.online) return <Alert kind="error">{tr("p.proxmox.hosts.de_agent_op_is_offline", { pve_node: host.pve_node, ago: ago(host.heartbeat_at) })}</Alert>;
  if (!host.supported)
    return (
      <Alert kind="info">
        {tr("p.proxmox.hosts.de_agent_op_spreekt_protocol", { pve_node: host.pve_node, protocol: host.protocol, protocol2: protocol })}{" "}
        <Link href="/nodes" className="underline">
          {tr("common.nodes_agents_bijwerken")}</Link>
        .
      </Alert>
    );

  // Verhuizen kan alleen binnen hetzelfde Proxmox-cluster.
  const targets = hosts.filter((h) => h.node_id !== host.node_id && h.cluster && h.cluster === host.cluster).map((h) => h.pve_node);

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="text-lg font-semibold">{host.pve_node}</h2>
        {isAdmin && inv.data && <Button onClick={() => setCreating(true)}>{tr("common.ct_maken")}</Button>}
      </div>
      {result?.kind === "success" && (
        <Alert kind="success">
          {tr("p.proxmox.hosts.taak_gestart_volg_hem_hieronder", { title: result.job.title })}</Alert>
      )}
      {result?.kind === "error" && <Alert kind="error">{result.message}</Alert>}
      <QueryState q={inv}>
        {inv.data && (
          <>
            <GuestTable inv={inv.data} isAdmin={isAdmin} targets={targets} pending={action.isPending} submit={submit} />
            <div className="grid gap-4 lg:grid-cols-2">
              <StorageCard inv={inv.data} />
              <TemplatesCard host={host} inv={inv.data} isAdmin={isAdmin} pending={action.isPending} submit={submit} />
            </div>
            {creating && <CreateCTDialog inv={inv.data} pending={action.isPending} submit={submit} onClose={() => setCreating(false)} />}
          </>
        )}
      </QueryState>
      <Card title={tr("p.proxmox.hosts.recente_taken")}>
        <JobList jobs={jobs.data ?? []} />
      </Card>
    </div>
  );
}

type Dialog = "settings" | "resize" | "snapshots" | "migrate" | "bootstrap" | "destroy";

function GuestTable({
  inv,
  isAdmin,
  targets,
  pending,
  submit,
}: {
  inv: PveInventory;
  isAdmin: boolean;
  targets: string[];
  pending: boolean;
  submit: Submit;
}) {
  const [filter, setFilter] = useState("");
  const [open, setOpen] = useState<{ guest: PveGuest; dialog: Dialog } | null>(null);
  const guests = useMemo(() => {
    const f = filter.trim().toLowerCase();
    return [...inv.guests]
      .filter((g) => !f || g.name.toLowerCase().includes(f) || String(g.vmid).includes(f) || (g.tags ?? []).some((t) => t.includes(f)))
      .sort((a, b) => a.vmid - b.vmid);
  }, [inv.guests, filter]);

  const quick = async (g: PveGuest, a: PveRun["action"], ask?: string) => {
    if (ask && !await askConfirm(ask)) return;
    void submit({ op: { action: a, type: g.type, vmid: g.vmid } });
  };

  const items = (g: PveGuest) => {
    const name = g.name || String(g.vmid);
    const running = g.status === "running";
    const out: { label: string; onClick: () => void; danger?: boolean }[] = [];
    if (g.template) {
      out.push({ label: tr("p.proxmox.hosts.instellingen"), onClick: () => setOpen({ guest: g, dialog: "settings" }) });
      out.push({ label: tr("common.verwijderen_3"), onClick: () => setOpen({ guest: g, dialog: "destroy" }), danger: true });
      return out;
    }
    if (running) {
      out.push({ label: tr("common.afsluiten"), onClick: () => quick(g, "shutdown", tr("common.f.netjes_afsluiten_vraag", { name })) });
      out.push({ label: tr("common.herstarten"), onClick: () => quick(g, "reboot", tr("common.f.herstarten_vraag", { name })) });
      if (g.type === "qemu") out.push({ label: tr("common.pauzeren"), onClick: () => quick(g, "suspend") });
    } else if (g.status === "paused" || g.status === "suspended") {
      out.push({ label: tr("common.hervatten"), onClick: () => quick(g, "resume") });
    } else {
      out.push({ label: tr("common.starten"), onClick: () => quick(g, "start") });
    }
    out.push({ label: tr("p.proxmox.hosts.instellingen"), onClick: () => setOpen({ guest: g, dialog: "settings" }) });
    out.push({ label: tr("p.proxmox.hosts.schijf_vergroten"), onClick: () => setOpen({ guest: g, dialog: "resize" }) });
    out.push({ label: tr("p.proxmox.hosts.snapshots"), onClick: () => setOpen({ guest: g, dialog: "snapshots" }) });
    if (targets.length > 0) out.push({ label: tr("p.proxmox.hosts.verhuizen"), onClick: () => setOpen({ guest: g, dialog: "migrate" }) });
    if (g.type === "lxc") out.push({ label: tr("p.proxmox.hosts.agent_erin_zetten"), onClick: () => setOpen({ guest: g, dialog: "bootstrap" }) });
    if (running || g.status === "paused" || g.status === "suspended")
      out.push({
        label: tr("common.hard_uitzetten"),
        onClick: () => quick(g, "stop", tr("p.proxmox.hosts.hard_uitzetten_dat_is_de", { name })),
        danger: true,
      });
    else out.push({ label: tr("common.verwijderen_3"), onClick: () => setOpen({ guest: g, dialog: "destroy" }), danger: true });
    return out;
  };

  return (
    <Card title={tr("p.proxmox.hosts.containers_en_vm_s", { count: inv.guests.filter((g) => !g.template).length })}>
      <div className="mb-3 max-w-xs">
        <Input placeholder={tr("p.proxmox.hosts.zoeken_op_naam_id_of")} value={filter} onChange={(e) => setFilter(e.target.value)} />
      </div>
      {guests.length === 0 ? (
        <Empty>{tr("common.niets_gevonden")}</Empty>
      ) : (
        <div className="overflow-x-auto">
          <table className={tableClass}>
            <thead className="border-b border-slate-200 dark:border-slate-800">
              <tr>
                <th className={thClass}>ID</th>
                <th className={thClass}>{tr("common.naam")}</th>
                <th className={thClass}>{tr("common.status")}</th>
                <th className={thClass}>CPU</th>
                <th className={thClass}>RAM</th>
                <th className={thClass}>{tr("common.schijven")}</th>
                <th className={thClass}>{tr("common.netwerk")}</th>
                <th className={thClass}>{tr("common.tags")}</th>
                {isAdmin && <th className={thClass} />}
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
              {guests.map((g) => {
                const st = vmStatusInfo(g.status);
                return (
                  <tr key={`${g.type}-${g.vmid}`}>
                    <td className={cx(tdClass, "font-mono")}>{g.vmid}</td>
                    <td className={tdClass}>
                      <div className="font-medium">{g.name || "—"}</div>
                      <div className="text-xs text-slate-500">
                        {pveTypeLabel(g.type)}
                        {g.template && " · template"}
                        {g.type === "lxc" && !g.unprivileged && " · privileged"}
                        {g.lock && tr("p.proxmox.hosts.vergrendeld", { v: g.lock })}
                      </div>
                    </td>
                    <td className={tdClass}>
                      <Badge tone={st.tone}>{st.label}</Badge>
                      {g.uptime ? <div className="text-xs text-slate-500">{formatDuration(g.uptime)}</div> : null}
                    </td>
                    <td className={tdClass}>{g.cores ?? "—"}</td>
                    <td className={tdClass}>{g.memory_mib ? `${g.memory_mib} MB` : "—"}</td>
                    <td className={cx(tdClass, "text-xs")}>
                      {(g.disks ?? []).map((d) => (
                        <div key={d.name}>
                          {d.name}: {d.storage} {d.size_gib} GB
                        </div>
                      ))}
                    </td>
                    <td className={cx(tdClass, "max-w-56 text-xs break-all text-slate-500")}>
                      {(g.nets ?? []).map((n) => (
                        <div key={n}>{n}</div>
                      ))}
                    </td>
                    <td className={tdClass}>
                      <Tags tags={g.tags ?? []} />
                    </td>
                    {isAdmin && (
                      <td className={cx(tdClass, "text-right")}>
                        <Menu items={items(g)} disabled={pending} />
                      </td>
                    )}
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
      {open?.dialog === "settings" && <SettingsDialog guest={open.guest} pending={pending} submit={submit} onClose={() => setOpen(null)} />}
      {open?.dialog === "resize" && <ResizeDialog guest={open.guest} pending={pending} submit={submit} onClose={() => setOpen(null)} />}
      {open?.dialog === "snapshots" && <SnapshotsDialog guest={open.guest} pending={pending} submit={submit} onClose={() => setOpen(null)} />}
      {open?.dialog === "migrate" && (
        <MigrateDialog guest={open.guest} targets={targets} inv={inv} pending={pending} submit={submit} onClose={() => setOpen(null)} />
      )}
      {open?.dialog === "bootstrap" && <BootstrapDialog guest={open.guest} pending={pending} submit={submit} onClose={() => setOpen(null)} />}
      {open?.dialog === "destroy" && <DestroyDialog guest={open.guest} pending={pending} submit={submit} onClose={() => setOpen(null)} />}
    </Card>
  );
}

function Actions({ onClose, pending, label, danger }: { onClose: () => void; pending: boolean; label: string; danger?: boolean }) {
  return (
    <div className="flex justify-end gap-2">
      <Button type="button" variant="secondary" onClick={onClose}>
        {tr("common.annuleren")}</Button>
      <Button type="submit" variant={danger ? "danger" : "primary"} disabled={pending}>
        {label}
      </Button>
    </div>
  );
}

const title = (g: PveGuest) => `${pveTypeLabel(g.type)} ${g.vmid}${g.name ? ` (${g.name})` : ""}`;
const ref = (g: PveGuest) => ({ type: g.type, vmid: g.vmid });

function SettingsDialog({ guest, pending, submit, onClose }: { guest: PveGuest; pending: boolean; submit: Submit; onClose: () => void }) {
  const ct = guest.type === "lxc";
  const [cores, setCores] = useState(String(guest.cores ?? ""));
  const [mem, setMem] = useState(String(guest.memory_mib ?? ""));
  const [swap, setSwap] = useState(String(guest.swap_mib ?? 0));
  const [onboot, setOnboot] = useState(!!guest.onboot);
  const [tags, setTags] = useState((guest.tags ?? []).join(" "));
  const [desc, setDesc] = useState(guest.description ?? "");
  const [ns, setNs] = useState(guest.nameserver ?? "");
  const [features, setFeatures] = useState(guest.features ?? "");
  return (
    <Modal title={tr("p.proxmox.hosts.instellingen_van", { title: title(guest) })} onClose={onClose}>
      <form
        className="space-y-4"
        onSubmit={async (e) => {
          e.preventDefault();
          const set: PveRun["set"] = {};
          if (cores && Number(cores) !== guest.cores) set.cores = Number(cores);
          if (mem && Number(mem) !== guest.memory_mib) set.memory_mib = Number(mem);
          if (ct && Number(swap) !== (guest.swap_mib ?? 0)) set.swap_mib = Number(swap);
          if (onboot !== !!guest.onboot) set.onboot = onboot;
          const t = tags.split(/[\s,;]+/).filter(Boolean);
          if (t.join(";") !== (guest.tags ?? []).join(";")) set.tags = t;
          if (desc !== (guest.description ?? "")) set.description = desc;
          if (ct && ns !== (guest.nameserver ?? "")) set.nameserver = ns.trim();
          if (ct && features !== (guest.features ?? "")) set.features = features.trim();
          if (Object.keys(set).length === 0) return onClose();
          if (await submit({ op: { action: "set", ...ref(guest), set } })) onClose();
        }}
      >
        <div className="grid grid-cols-3 gap-3">
          <Field label={tr("p.proxmox.hosts.cpu_kernen")} htmlFor="s-cores">
            <Input id="s-cores" type="number" min={1} max={512} value={cores} onChange={(e) => setCores(e.target.value)} />
          </Field>
          <Field label="RAM (MB)" htmlFor="s-mem">
            <Input id="s-mem" type="number" min={16} step={256} value={mem} onChange={(e) => setMem(e.target.value)} />
          </Field>
          {ct && (
            <Field label={tr("p.proxmox.hosts.swap_mb")} htmlFor="s-swap">
              <Input id="s-swap" type="number" min={0} step={256} value={swap} onChange={(e) => setSwap(e.target.value)} />
            </Field>
          )}
        </div>
        <Field label={tr("common.tags")} htmlFor="s-tags" hint={tr("p.proxmox.hosts.gescheiden_door_spaties")}>
          <Input id="s-tags" value={tags} onChange={(e) => setTags(e.target.value)} />
        </Field>
        {ct && (
          <div className="grid grid-cols-2 gap-3">
            <Field label={tr("common.dns_servers")} htmlFor="s-ns" hint={tr("p.proxmox.hosts.gescheiden_door_spaties_leeg_is")}>
              <Input id="s-ns" value={ns} onChange={(e) => setNs(e.target.value)} />
            </Field>
            <Field label={tr("p.proxmox.hosts.features")} htmlFor="s-feat" hint={tr("p.proxmox.hosts.zoals_nesting_1_keyctl_1")}>
              <Input id="s-feat" value={features} onChange={(e) => setFeatures(e.target.value)} />
            </Field>
          </div>
        )}
        <Field label={tr("common.beschrijving")} htmlFor="s-desc">
          <Textarea id="s-desc" rows={3} value={desc} onChange={(e) => setDesc(e.target.value)} />
        </Field>
        <label className="flex items-center gap-2 text-sm">
          <input type="checkbox" checked={onboot} onChange={(e) => setOnboot(e.target.checked)} />
          {tr("p.proxmox.hosts.starten_als_de_host_opstart")}</label>
        <p className="text-xs text-slate-500">{tr("p.proxmox.hosts.cpu_en_ram_gelden_bij")}</p>
        <Actions onClose={onClose} pending={pending} label={tr("common.opslaan")} />
      </form>
    </Modal>
  );
}

function ResizeDialog({ guest, pending, submit, onClose }: { guest: PveGuest; pending: boolean; submit: Submit; onClose: () => void }) {
  const disks = guest.disks ?? [];
  const [disk, setDisk] = useState(disks[0]?.name ?? "");
  const [add, setAdd] = useState("4");
  return (
    <Modal title={tr("p.proxmox.hosts.schijf_vergroten_van", { title: title(guest) })} onClose={onClose}>
      <form
        className="space-y-4"
        onSubmit={async (e) => {
          e.preventDefault();
          if (await submit({ op: { action: "resize", ...ref(guest), disk, size: `+${Number(add)}G` } })) onClose();
        }}
      >
        <Field label={tr("common.schijf_2")} htmlFor="r-disk">
          <Select id="r-disk" value={disk} onChange={(e) => setDisk(e.target.value)}>
            {disks.map((d) => (
              <option key={d.name} value={d.name}>
                {d.name} ({d.storage}, {d.size_gib} GB)
              </option>
            ))}
          </Select>
        </Field>
        <Field label={tr("p.proxmox.hosts.erbij_gb")} htmlFor="r-add" hint={tr("p.proxmox.hosts.verkleinen_kan_proxmox_niet")}>
          <Input id="r-add" type="number" min={1} value={add} onChange={(e) => setAdd(e.target.value)} />
        </Field>
        <Actions onClose={onClose} pending={pending || !disk || Number(add) < 1} label={tr("p.proxmox.hosts.vergroten")} />
      </form>
    </Modal>
  );
}

function SnapshotsDialog({ guest, pending, submit, onClose }: { guest: PveGuest; pending: boolean; submit: Submit; onClose: () => void }) {
  const [name, setName] = useState(() => `cf-${new Date().toISOString().slice(0, 16).replace(/[-:T]/g, "")}`);
  const [desc, setDesc] = useState("");
  const [vmstate, setVmstate] = useState(false);
  const canState = guest.type === "qemu" && guest.status === "running";
  const snaps = (guest.snapshots ?? []).filter((s) => s.name !== "current");
  return (
    <Modal title={tr("p.proxmox.hosts.snapshots_van", { title: title(guest) })} onClose={onClose} wide>
      <div className="space-y-5">
        {snaps.length === 0 ? (
          <Empty>{tr("p.proxmox.hosts.nog_geen_snapshots")}</Empty>
        ) : (
          <table className={tableClass}>
            <thead>
              <tr>
                <th className={thClass}>{tr("common.naam")}</th>
                <th className={thClass}>{tr("common.wanneer")}</th>
                <th className={thClass}>{tr("common.beschrijving")}</th>
                <th className={thClass} />
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
              {snaps.map((s) => (
                <tr key={s.name}>
                  <td className={cx(tdClass, "font-mono")}>{s.name}</td>
                  <td className={tdClass}>{s.time ? ago(s.time) : "—"}</td>
                  <td className={cx(tdClass, "text-xs")}>{s.description}</td>
                  <td className={cx(tdClass, "text-right whitespace-nowrap")}>
                    <Button
                      variant="secondary"
                      disabled={pending}
                      onClick={async () => {
                        if (!await askConfirm(tr("p.proxmox.hosts.terugzetten_naar_wat_sindsdien_veranderd", { title: title(guest), name: s.name }))) return;
                        if (await submit({ op: { action: "rollback", ...ref(guest), snapshot: s.name } })) onClose();
                      }}
                    >
                      {tr("common.terugzetten")}</Button>{" "}
                    <Button
                      variant="secondary-danger"
                      disabled={pending}
                      onClick={async () => {
                        if (!await askConfirm(tr("p.proxmox.hosts.snapshot_weggooien", { name: s.name }))) return;
                        if (await submit({ op: { action: "delsnapshot", ...ref(guest), snapshot: s.name } })) onClose();
                      }}
                    >
                      {tr("common.weg_2")}</Button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
        <form
          className="space-y-3 border-t border-slate-200 pt-4 dark:border-slate-800"
          onSubmit={async (e) => {
            e.preventDefault();
            if (await submit({ op: { action: "snapshot", ...ref(guest), snapshot: name.trim(), description: desc, vmstate: canState && vmstate } }))
              onClose();
          }}
        >
          <div className="grid grid-cols-2 gap-3">
            <Field label={tr("p.proxmox.hosts.nieuwe_snapshot")} htmlFor="sn-name" hint={tr("p.proxmox.hosts.begint_met_een_letter_letters")}>
              <Input id="sn-name" value={name} onChange={(e) => setName(e.target.value)} maxLength={40} />
            </Field>
            <Field label={tr("common.beschrijving")} htmlFor="sn-desc">
              <Input id="sn-desc" value={desc} onChange={(e) => setDesc(e.target.value)} maxLength={500} />
            </Field>
          </div>
          {canState && (
            <label className="flex items-center gap-2 text-sm">
              <input type="checkbox" checked={vmstate} onChange={(e) => setVmstate(e.target.checked)} />
              {tr("p.proxmox.hosts.geheugen_meenemen")}</label>
          )}
          <Actions onClose={onClose} pending={pending || !name.trim()} label={tr("common.snapshot_maken")} />
        </form>
      </div>
    </Modal>
  );
}

function MigrateDialog({
  guest,
  targets,
  inv,
  pending,
  submit,
  onClose,
}: {
  guest: PveGuest;
  targets: string[];
  inv: PveInventory;
  pending: boolean;
  submit: Submit;
  onClose: () => void;
}) {
  const [target, setTarget] = useState(targets[0] ?? "");
  const [storage, setStorage] = useState("");
  const running = guest.status === "running";
  return (
    <Modal title={tr("common.f.verhuizen", { name: title(guest) })} onClose={onClose}>
      <form
        className="space-y-4"
        onSubmit={async (e) => {
          e.preventDefault();
          if (await submit({ op: { action: "migrate", ...ref(guest), target, target_storage: storage || undefined } })) onClose();
        }}
      >
        <Field label={tr("common.naar_host")} htmlFor="m-target">
          <Select id="m-target" value={target} onChange={(e) => setTarget(e.target.value)}>
            {targets.map((t) => (
              <option key={t}>{t}</option>
            ))}
          </Select>
        </Field>
        <Field label={tr("p.proxmox.hosts.doelstorage")} htmlFor="m-storage" hint={tr("p.proxmox.hosts.leeg_houdt_dezelfde_naam_die")}>
          <Select id="m-storage" value={storage} onChange={(e) => setStorage(e.target.value)}>
            <option value="">{tr("p.proxmox.hosts.zelfde_storage")}</option>
            {inv.storages
              .filter((s) => s.content.includes(guest.type === "lxc" ? "rootdir" : "images"))
              .map((s) => (
                <option key={s.name}>{s.name}</option>
              ))}
          </Select>
        </Field>
        {running && guest.type === "lxc" && (
          <p className="text-xs text-slate-500">{tr("p.proxmox.hosts.een_draaiende_ct_gaat_even")}</p>
        )}
        <Actions onClose={onClose} pending={pending || !target} label={tr("common.verhuizen")} />
      </form>
    </Modal>
  );
}

function BootstrapDialog({ guest, pending, submit, onClose }: { guest: PveGuest; pending: boolean; submit: Submit; onClose: () => void }) {
  const [server, setServer] = useState(defaultServerURL);
  return (
    <Modal title={tr("p.proxmox.hosts.agent_in_zetten", { title: title(guest) })} onClose={onClose}>
      <form
        className="space-y-4"
        onSubmit={async (e) => {
          e.preventDefault();
          if (await submit({ op: { action: "bootstrap", ...ref(guest) }, server_url: server.trim() })) onClose();
        }}
      >
        <p className="text-sm text-slate-600 dark:text-slate-300">
          {tr("p.proxmox.hosts.de_host_zet_cf_agent")}</p>
        <Field label={tr("common.adres_van_clusterforge")} htmlFor="b-server" hint={tr("p.proxmox.hosts.zoals_de_ct_het_bereikt")}>
          <Input id="b-server" value={server} onChange={(e) => setServer(e.target.value)} placeholder="http://192.0.2.10:8080" />
        </Field>
        <Actions onClose={onClose} pending={pending || !server.trim()} label={tr("p.proxmox.hosts.agent_installeren")} />
      </form>
    </Modal>
  );
}

function DestroyDialog({ guest, pending, submit, onClose }: { guest: PveGuest; pending: boolean; submit: Submit; onClose: () => void }) {
  const [confirm, setConfirm] = useState("");
  const want = guest.name || String(guest.vmid);
  const ok = confirm.trim() === want || confirm.trim() === String(guest.vmid);
  return (
    <Modal title={tr("p.proxmox.hosts.verwijderen", { v: title(guest) })} onClose={onClose}>
      <form
        className="space-y-4"
        onSubmit={async (e) => {
          e.preventDefault();
          if (await submit({ op: { action: "destroy", ...ref(guest) }, confirm: confirm.trim() })) onClose();
        }}
      >
        <Alert kind="error">
          {tr("p.proxmox.hosts.dit_gooit_de_en_al", { pveTypeLabel: pveTypeLabel(guest.type) })}</Alert>
        <Field label={tr("p.proxmox.hosts.tik_over", { want })} htmlFor="d-confirm">
          <Input id="d-confirm" value={confirm} onChange={(e) => setConfirm(e.target.value)} autoComplete="off" />
        </Field>
        <Actions onClose={onClose} pending={pending || !ok} label={tr("common.definitief_verwijderen")} danger />
      </form>
    </Modal>
  );
}

function StorageCard({ inv }: { inv: PveInventory }) {
  return (
    <Card title={tr("common.storage")}>
      <table className={tableClass}>
        <thead>
          <tr>
            <th className={thClass}>{tr("common.naam")}</th>
            <th className={thClass}>{tr("common.inhoud")}</th>
            <th className={thClass}>{tr("common.vrij")}</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
          {inv.storages.map((s) => (
            <tr key={s.name}>
              <td className={tdClass}>
                <div className="font-medium">{s.name}</div>
                <div className="text-xs text-slate-500">
                  {s.type}
                  {s.shared && tr("common.f.gedeeld_suffix")}
                  {!s.active && tr("p.proxmox.hosts.niet_actief")}
                </div>
              </td>
              <td className={cx(tdClass, "text-xs")}>{s.content}</td>
              <td className={tdClass}>
                {s.total > 0 ? (
                  <>
                    {tr("common.van_3", { formatBytes: formatBytes(s.avail), formatBytes2: formatBytes(s.total) })}<div className="text-xs text-slate-500">{percent(s.total - s.avail, s.total)}{tr("p.proxmox.hosts.gebruikt")}</div>
                  </>
                ) : (
                  "—"
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </Card>
  );
}

function TemplatesCard({
  host,
  inv,
  isAdmin,
  pending,
  submit,
}: {
  host: PveHost;
  inv: PveInventory;
  isAdmin: boolean;
  pending: boolean;
  submit: Submit;
}) {
  const [browsing, setBrowsing] = useState(false);
  const avail = usePveAvailable(host.node_id, browsing);
  const stores = inv.storages.filter((s) => s.content.split(",").includes("vztmpl"));
  const [storage, setStorage] = useState(stores[0]?.name ?? "");
  const [filter, setFilter] = useState("debian");
  const have = new Set(inv.templates.map((t) => t.volid.split("/").pop()));
  return (
    <Card title={tr("p.proxmox.hosts.containertemplates")}>
      {inv.templates.length === 0 ? (
        <Empty>{tr("p.proxmox.hosts.nog_geen_templates_op_deze")}</Empty>
      ) : (
        <ul className="space-y-1 text-sm">
          {inv.templates.map((t) => (
            <li key={t.volid} className="flex justify-between gap-2">
              <span className="font-mono text-xs break-all">{t.volid}</span>
              <span className="text-xs whitespace-nowrap text-slate-500">{formatBytes(t.size)}</span>
            </li>
          ))}
        </ul>
      )}
      {isAdmin && (
        <div className="mt-4 space-y-3 border-t border-slate-200 pt-3 dark:border-slate-800">
          {!browsing ? (
            <div className="flex flex-wrap gap-2">
              <Button
                variant="secondary"
                disabled={pending || !storage}
                onClick={() => void submit({ op: { action: "template", template: { storage, match: "debian-13-standard_" } } })}
              >
                {tr("p.proxmox.hosts.nieuwste_debian_13_ophalen")}</Button>
              <Button variant="ghost" onClick={() => setBrowsing(true)}>
                {tr("p.proxmox.hosts.andere_template_kiezen")}</Button>
            </div>
          ) : (
            <>
              <div className="flex flex-wrap gap-2">
                <Select value={storage} onChange={(e) => setStorage(e.target.value)} className="w-40">
                  {stores.map((s) => (
                    <option key={s.name}>{s.name}</option>
                  ))}
                </Select>
                <Input value={filter} onChange={(e) => setFilter(e.target.value)} placeholder={tr("common.zoeken")} className="w-48" />
              </div>
              <QueryState q={avail}>
                <ul className="max-h-64 space-y-1 overflow-y-auto text-sm">
                  {(avail.data ?? [])
                    .filter((a) => a.section === "system" && a.file.includes(filter.trim()))
                    .map((a) => (
                      <li key={a.file} className="flex items-center justify-between gap-2">
                        <span className="font-mono text-xs break-all">{a.file}</span>
                        {have.has(a.file) ? (
                          <span className="text-xs text-slate-500">{tr("p.proxmox.hosts.staat_er")}</span>
                        ) : (
                          <Button
                            variant="secondary"
                            disabled={pending || !storage}
                            onClick={() => void submit({ op: { action: "template", template: { storage, file: a.file } } })}
                          >
                            {tr("common.ophalen")}</Button>
                        )}
                      </li>
                    ))}
                </ul>
              </QueryState>
            </>
          )}
          {stores.length === 0 && <p className="text-xs text-amber-700 dark:text-amber-400">{tr("p.proxmox.hosts.geen_storage_met_inhoud_vztmpl")}</p>}
        </div>
      )}
    </Card>
  );
}

// subnetInfo geeft de gateway (eerste adres van het subnet) en het
// volgnummer van het adres in het subnet.
function subnetInfo(cidr: string): { gw: string; host: number } | null {
  const m = /^(\d+)\.(\d+)\.(\d+)\.(\d+)\/(\d+)$/.exec(cidr.trim());
  if (!m) return null;
  const ip = m.slice(1, 5).map(Number);
  const bits = Number(m[5]);
  if (ip.some((p) => p > 255) || bits < 8 || bits > 30) return null;
  const n = ((ip[0] << 24) | (ip[1] << 16) | (ip[2] << 8) | ip[3]) >>> 0;
  const net = (n & ((~0 << (32 - bits)) >>> 0)) >>> 0;
  const gw = net + 1;
  return { gw: [gw >>> 24, (gw >>> 16) & 255, (gw >>> 8) & 255, gw & 255].join("."), host: n - net };
}

function CreateCTDialog({ inv, pending, submit, onClose }: { inv: PveInventory; pending: boolean; submit: Submit; onClose: () => void }) {
  const used = new Set(inv.used_ids);
  const freeID = useMemo(() => {
    let id = 100;
    while (used.has(id)) id++;
    return id;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [inv.used_ids]);
  const disks = inv.storages.filter((s) => s.active && s.content.split(",").includes("rootdir"));
  const [vmid, setVmid] = useState(String(freeID));
  const [c, setC] = useState<PveCreate>({
    hostname: "",
    ostemplate: inv.templates.find((t) => t.volid.includes("debian-13"))?.volid ?? inv.templates[0]?.volid ?? "",
    cores: 2,
    memory_mib: 2048,
    swap_mib: 512,
    storage: disks[0]?.name ?? "",
    disk_gib: 16,
    bridge: inv.bridges.includes("vmbr0") ? "vmbr0" : (inv.bridges[0] ?? ""),
    address: "",
    gateway: "",
    host_keys: true,
    nesting: true,
    onboot: true,
    start: true,
  });
  const [vlan, setVlan] = useState("");
  const [dns, setDns] = useState("");
  const [keys, setKeys] = useState("");
  const set = <K extends keyof PveCreate>(k: K, v: PveCreate[K]) => setC((o) => ({ ...o, [k]: v }));

  const parsed = c.address ? subnetInfo(c.address) : null;
  const reserved = parsed !== null && parsed.host >= 1 && parsed.host <= 3;
  const idTaken = used.has(Number(vmid));

  return (
    <Modal title={tr("p.proxmox.hosts.ct_maken_op", { node: inv.node })} onClose={onClose} wide>
      <form
        className="space-y-4"
        onSubmit={async (e) => {
          e.preventDefault();
          const create: PveCreate = {
            ...c,
            hostname: c.hostname.trim(),
            vlan: vlan ? Number(vlan) : undefined,
            address: c.address?.trim() || undefined,
            gateway: c.address?.trim() ? c.gateway?.trim() || parsed?.gw : undefined,
            dns: dns.split(/[\s,]+/).filter(Boolean),
            ssh_keys: keys
              .split("\n")
              .map((k) => k.trim())
              .filter(Boolean),
          };
          if (await submit({ op: { action: "create_ct", type: "lxc", vmid: Number(vmid), create } })) onClose();
        }}
      >
        <div className="grid gap-3 sm:grid-cols-3">
          <Field label="CTID" htmlFor="c-id" hint={idTaken ? tr("p.proxmox.hosts.dit_nummer_is_al_in") : undefined}>
            <Input id="c-id" type="number" min={100} value={vmid} onChange={(e) => setVmid(e.target.value)} />
          </Field>
          <Field label={tr("common.hostname")} htmlFor="c-name">
            <Input id="c-name" value={c.hostname} onChange={(e) => set("hostname", e.target.value)} placeholder="web-01" required />
          </Field>
          <Field label={tr("common.template")} htmlFor="c-tmpl" hint={inv.templates.length === 0 ? tr("p.proxmox.hosts.haal_eerst_een_template_op") : undefined}>
            <Select id="c-tmpl" value={c.ostemplate} onChange={(e) => set("ostemplate", e.target.value)}>
              {inv.templates.map((t) => (
                <option key={t.volid} value={t.volid}>
                  {t.volid.split("/").pop()}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={tr("p.proxmox.hosts.cpu_kernen")} htmlFor="c-cores">
            <Input id="c-cores" type="number" min={1} value={c.cores} onChange={(e) => set("cores", Number(e.target.value))} />
          </Field>
          <Field label="RAM (MB)" htmlFor="c-mem">
            <Input id="c-mem" type="number" min={128} step={256} value={c.memory_mib} onChange={(e) => set("memory_mib", Number(e.target.value))} />
          </Field>
          <Field label={tr("p.proxmox.hosts.swap_mb")} htmlFor="c-swap">
            <Input id="c-swap" type="number" min={0} step={256} value={c.swap_mib} onChange={(e) => set("swap_mib", Number(e.target.value))} />
          </Field>
          <Field label={tr("common.storage")} htmlFor="c-storage">
            <Select id="c-storage" value={c.storage} onChange={(e) => set("storage", e.target.value)}>
              {disks.map((s) => (
                <option key={s.name} value={s.name}>
                  {tr("p.proxmox.hosts.vrij", { name: s.name, formatBytes: formatBytes(s.avail) })}</option>
              ))}
            </Select>
          </Field>
          <Field label={tr("p.proxmox.hosts.schijf_gb")} htmlFor="c-disk">
            <Input id="c-disk" type="number" min={1} value={c.disk_gib} onChange={(e) => set("disk_gib", Number(e.target.value))} />
          </Field>
          <Field label={tr("common.bridge")} htmlFor="c-bridge">
            <Select id="c-bridge" value={c.bridge} onChange={(e) => set("bridge", e.target.value)}>
              {inv.bridges.map((b) => (
                <option key={b}>{b}</option>
              ))}
            </Select>
          </Field>
          <Field label="VLAN" htmlFor="c-vlan" hint={tr("p.proxmox.hosts.leeg_zonder_tag")}>
            <Input id="c-vlan" type="number" min={1} max={4094} value={vlan} onChange={(e) => setVlan(e.target.value)} />
          </Field>
          <Field label={tr("common.ip_adres")} htmlFor="c-ip" hint={reserved ? tr("p.proxmox.hosts.de_eerste_drie_adressen_zijn") : tr("p.proxmox.hosts.zoals_192_168_10_150")}>
            <Input id="c-ip" value={c.address} onChange={(e) => set("address", e.target.value)} placeholder="192.0.2.150/24" />
          </Field>
          <Field label={tr("common.gateway")} htmlFor="c-gw" hint={parsed ? tr("p.proxmox.hosts.leeg_is", { gw: parsed.gw }) : undefined}>
            <Input id="c-gw" value={c.gateway} onChange={(e) => set("gateway", e.target.value)} placeholder={parsed?.gw ?? ""} />
          </Field>
          <Field label={tr("common.dns_servers")} htmlFor="c-dns" hint={tr("p.proxmox.hosts.leeg_is_die_van_de")}>
            <Input id="c-dns" value={dns} onChange={(e) => setDns(e.target.value)} />
          </Field>
        </div>
        <Field label={tr("p.proxmox.hosts.extra_ssh_sleutels")} htmlFor="c-keys" hint={tr("p.proxmox.hosts.een_per_regel_de_sleutels")}>
          <Textarea id="c-keys" rows={2} value={keys} onChange={(e) => setKeys(e.target.value)} />
        </Field>
        <div className="flex flex-wrap gap-4 text-sm">
          <label className="flex items-center gap-2">
            <input type="checkbox" checked={!!c.host_keys} onChange={(e) => set("host_keys", e.target.checked)} />
            {tr("p.proxmox.hosts.ssh_sleutels_van_de_host")}</label>
          <label className="flex items-center gap-2">
            <input type="checkbox" checked={!!c.nesting} onChange={(e) => set("nesting", e.target.checked)} />
            {tr("p.proxmox.hosts.nesting_nodig_voor_docker")}</label>
          <label className="flex items-center gap-2">
            <input type="checkbox" checked={!!c.privileged} onChange={(e) => set("privileged", e.target.checked)} />
            {tr("p.proxmox.hosts.privileged")}</label>
          <label className="flex items-center gap-2">
            <input type="checkbox" checked={!!c.onboot} onChange={(e) => set("onboot", e.target.checked)} />
            {tr("p.proxmox.hosts.starten_met_de_host")}</label>
          <label className="flex items-center gap-2">
            <input type="checkbox" checked={!!c.start} onChange={(e) => set("start", e.target.checked)} />
            {tr("p.proxmox.hosts.meteen_starten")}</label>
        </div>
        <p className="text-xs text-slate-500">
          {tr("p.proxmox.hosts.wil_je_er_meteen_een")}{" "}
          <Link href="/clusters/uitrollen" className="underline">
            {tr("common.cluster_uitrollen")}</Link>{" "}
          {tr("p.proxmox.hosts.met_nieuwe_ct_s_die")}</p>
        <Actions onClose={onClose} pending={pending || reserved || idTaken || !c.hostname.trim() || !c.ostemplate || !c.storage} label={tr("common.ct_maken")} />
      </form>
    </Modal>
  );
}
