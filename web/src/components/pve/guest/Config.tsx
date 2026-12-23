"use client";

import { useState } from "react";
import type { GuestCtx } from "@/app/(app)/proxmox/gast/page";
import { askConfirm } from "@/components/Confirm";
import { Empty, formatBytes, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { ActionMenu, TypedConfirm } from "@/components/pve/bits";
import { checkAddress, firstHost, holds, useNodeBits, VolumePicker } from "@/components/pve/CreateGuest";
import { Check, FormModal, freeIndex, joinProps } from "@/components/pve/guest/common";
import { Alert, Badge, Button, Card, Field, Input, Select, Textarea } from "@/components/ui";
import { diskKeys, parseProps, splitTags, type GuestConfig, type PveCall } from "@/lib/pve";
import { tr } from "@/lib/tr";

// Hardware, cloud-init en opties van één gast (fase 26 M2). Alles gaat als
// pvesh set op .../config; wat pas na een herstart werkt, toont de pagina als
// "wacht op herstart".

const n = (v: unknown) => Number(v ?? 0) || 0;

// sizeOf leest "size=32G" als bytes.
function sizeOf(v: string | number | undefined): number {
  const m = /(?:^|,)size=(\d+(?:\.\d+)?)([KMGT]?)/.exec(String(v ?? ""));
  if (!m) return 0;
  const mult = { "": 1, K: 2 ** 10, M: 2 ** 20, G: 2 ** 30, T: 2 ** 40 }[m[2] as "" | "K" | "M" | "G" | "T"];
  return Number(m[1]) * mult;
}

const isCdrom = (v: string | number | undefined) => /(?:^|,)media=cdrom/.test(String(v ?? ""));
const volumeOf = (v: string | number | undefined) => String(v ?? "").split(",")[0];
const onStorage = (vol: string) => /^[a-zA-Z][\w.-]*:/.test(vol) && !vol.startsWith("/");

function sortKeys(cfg: GuestConfig, re: RegExp) {
  return Object.keys(cfg)
    .filter((k) => re.test(k))
    .sort((a, b) => a.localeCompare(b, undefined, { numeric: true }));
}

// --- Hardware ---

export function HardwareTab({ ctx }: { ctx: GuestCtx }) {
  const { config: cfg, type } = ctx;
  const [dialog, setDialog] = useState<
    | { kind: "resources" }
    | { kind: "resize"; key: string }
    | { kind: "move"; key: string }
    | { kind: "unused"; key: string }
    | { kind: "iso"; key: string }
    | { kind: "disk" }
    | { kind: "net"; key: string; isNew: boolean }
    | null
  >(null);
  const close = () => setDialog(null);
  const disks = sortKeys(cfg, diskKeys);
  const nets = sortKeys(cfg, /^net\d+$/);
  const edit = ctx.isAdmin;

  const detach = async (key: string) => {
    const cd = isCdrom(cfg[key]);
    const msg = cd
      ? tr("c.pve.guest.config.het_cd_station_verwijderen", { key })
      : tr("c.pve.guest.config.loskoppelen_de_schijf_blijft_bestaan", { key });
    if (!(await askConfirm(msg))) return;
    void ctx.run({ method: "set", path: `${ctx.path}/config`, params: { delete: key } });
  };

  const reattach = (key: string) => {
    const vol = volumeOf(cfg[key]);
    const i = freeIndex(cfg, "scsi");
    if (i < 0) return;
    void ctx.run({ method: "set", path: `${ctx.path}/config`, params: { [`scsi${i}`]: vol } });
  };

  const removeNet = async (key: string) => {
    if (!(await askConfirm(tr("c.pve.guest.config.netwerkkaart_verwijderen", { key })))) return;
    void ctx.run({ method: "set", path: `${ctx.path}/config`, params: { delete: key } });
  };

  return (
    <div className="space-y-4">
      <Card
        title={
          <span className="flex items-center justify-between gap-2">
            <span>{tr("c.pve.guest.config.processor_en_geheugen")}</span>
            {edit && (
              <Button variant="secondary" disabled={ctx.pending} onClick={() => setDialog({ kind: "resources" })}>
                {tr("common.wijzigen")}</Button>
            )}
          </span>
        }
      >
        <dl className="grid gap-x-6 gap-y-2 text-sm sm:grid-cols-2 lg:grid-cols-4">
          <Item label={tr("common.geheugen")} value={`${n(cfg.memory) || 512} MiB`} />
          {type === "qemu" ? (
            <>
              <Item label={tr("c.pve.guest.config.ballon_minimum")} value={cfg.balloon === undefined ? "standaard" : n(cfg.balloon) === 0 ? tr("common.uit") : `${n(cfg.balloon)} MiB`} />
              <Item label="vCPU's" value={`${(n(cfg.sockets) || 1) * (n(cfg.cores) || 1)} (${n(cfg.sockets) || 1} × ${n(cfg.cores) || 1})`} />
              <Item label={tr("c.pve.guest.config.cpu_type")} value={String(cfg.cpu ?? tr("c.pve.guest.config.kvm64_standaard"))} />
              <Item label="BIOS" value={cfg.bios === "ovmf" ? "UEFI (OVMF)" : "SeaBIOS"} />
              <Item label={tr("common.machine")} value={String(cfg.machine ?? "i440fx")} />
              <Item label={tr("c.pve.guest.config.scsi_controller")} value={String(cfg.scsihw ?? "lsi")} />
              <Item label={tr("c.pve.guest.config.besturingssysteem")} value={String(cfg.ostype ?? "–")} />
            </>
          ) : (
            <>
              <Item label={tr("c.pve.guest.config.swap")} value={`${n(cfg.swap)} MiB`} />
              <Item label={tr("c.pve.guest.config.kernen")} value={cfg.cores === undefined ? tr("common.alle") : String(cfg.cores)} />
              <Item label={tr("c.pve.guest.config.cpu_limiet")} value={cfg.cpulimit ? String(cfg.cpulimit) : tr("common.geen_2")} />
              <Item label={tr("common.soort")} value={n(cfg.unprivileged) ? tr("c.pve.guest.config.zonder_rechten_unprivileged") : tr("c.pve.guest.config.met_rechten_privileged")} />
            </>
          )}
        </dl>
      </Card>

      <Card
        title={
          <span className="flex items-center justify-between gap-2">
            <span>{tr("common.schijven")}</span>
            {edit && (
              <Button variant="secondary" disabled={ctx.pending} onClick={() => setDialog({ kind: "disk" })}>
                {tr("c.pve.guest.config.schijf_toevoegen")}</Button>
            )}
          </span>
        }
      >
        {disks.length === 0 ? (
          <Empty>{tr("c.pve.guest.config.geen_schijven")}</Empty>
        ) : (
          <div className="relative -mx-4 overflow-x-auto sm:mx-0">
            <table className={tableClass}>
              <thead>
                <tr>
                  <th className={thClass}>{tr("common.sleutel")}</th>
                  <th className={thClass}>{tr("common.volume")}</th>
                  <th className={thClass}>{tr("common.grootte")}</th>
                  <th className={thClass}>{tr("common.opties")}</th>
                  <th className={`${thClass} relative`}>
                    <span className="sr-only">{tr("common.acties")}</span>
                  </th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {disks.map((k) => {
                  const v = cfg[k];
                  const props = parseProps(v);
                  const vol = props[""] ?? "";
                  const cd = isCdrom(v);
                  const unused = k.startsWith("unused");
                  const stored = onStorage(vol);
                  const extra = Object.entries(props)
                    .filter(([key]) => key !== "" && key !== "size" && key !== "media")
                    .map(([key, val]) => `${key}=${val}`)
                    .join(", ");
                  const items: { label: string; onClick: () => void; danger?: boolean }[] = [];
                  if (cd) {
                    items.push({ label: tr("c.pve.guest.config.iso_wisselen"), onClick: () => setDialog({ kind: "iso", key: k }) });
                    items.push({ label: tr("c.pve.guest.config.cd_station_verwijderen"), onClick: () => void detach(k), danger: true });
                  } else if (unused) {
                    if (type === "qemu") items.push({ label: tr("c.pve.guest.config.weer_koppelen"), onClick: () => reattach(k) });
                    items.push({ label: tr("common.definitief_verwijderen"), onClick: () => setDialog({ kind: "unused", key: k }), danger: true });
                  } else {
                    if (stored && !k.startsWith("efidisk") && !k.startsWith("tpmstate")) items.push({ label: tr("c.pve.guest.config.groter_maken"), onClick: () => setDialog({ kind: "resize", key: k }) });
                    if (stored) items.push({ label: tr("c.pve.guest.config.naar_andere_storage"), onClick: () => setDialog({ kind: "move", key: k }) });
                    if (k !== "rootfs") items.push({ label: tr("c.pve.guest.config.loskoppelen"), onClick: () => void detach(k), danger: true });
                  }
                  return (
                    <tr key={k}>
                      <td className={tdClass + " font-mono text-xs"}>{k}</td>
                      <td className={tdClass + " font-mono text-xs break-all"}>
                        {vol}
                        {cd && (
                          <span className="ml-1">
                            <Badge>cd/dvd</Badge>
                          </span>
                        )}
                        {unused && (
                          <span className="ml-1">
                            <Badge tone="amber">{tr("common.ongebruikt")}</Badge>
                          </span>
                        )}
                      </td>
                      <td className={tdClass + " whitespace-nowrap tabular-nums"}>{sizeOf(v) ? formatBytes(sizeOf(v)) : "–"}</td>
                      <td className={tdClass + " text-xs text-slate-500"}>{extra || "–"}</td>
                      <td className={tdClass + " text-right"}>{edit && items.length > 0 && <ActionMenu items={items} disabled={ctx.pending} />}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </Card>

      <Card
        title={
          <span className="flex items-center justify-between gap-2">
            <span>{tr("common.netwerk")}</span>
            {edit && (
              <Button
                variant="secondary"
                disabled={ctx.pending}
                onClick={() => setDialog({ kind: "net", key: `net${freeIndex(cfg, "net")}`, isNew: true })}
              >
                {tr("c.pve.guest.config.netwerkkaart_toevoegen")}</Button>
            )}
          </span>
        }
      >
        {nets.length === 0 ? (
          <Empty>{tr("c.pve.guest.config.geen_netwerkkaarten")}</Empty>
        ) : (
          <div className="relative -mx-4 overflow-x-auto sm:mx-0">
            <table className={tableClass}>
              <thead>
                <tr>
                  <th className={thClass}>{tr("common.sleutel")}</th>
                  <th className={thClass}>{tr("common.bridge")}</th>
                  <th className={thClass}>VLAN</th>
                  <th className={thClass}>MAC</th>
                  <th className={thClass}>{type === "lxc" ? tr("common.adres") : tr("common.model")}</th>
                  <th className={thClass}>{tr("common.firewall")}</th>
                  <th className={`${thClass} relative`}>
                    <span className="sr-only">{tr("common.acties")}</span>
                  </th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {nets.map((k) => {
                  const p = parseProps(cfg[k]);
                  const model = Object.keys(p).find((x) => nicModels.includes(x));
                  return (
                    <tr key={k}>
                      <td className={tdClass + " font-mono text-xs"}>
                        {k}
                        {p.name && <span className="text-slate-500"> ({p.name})</span>}
                      </td>
                      <td className={tdClass}>{p.bridge ?? "–"}</td>
                      <td className={tdClass}>{p.tag ?? "–"}</td>
                      <td className={tdClass + " font-mono text-xs"}>{type === "lxc" ? (p.hwaddr ?? "–") : model ? p[model] : "–"}</td>
                      <td className={tdClass + " text-xs"}>{type === "lxc" ? [p.ip, p.gw && `gw ${p.gw}`].filter(Boolean).join(", ") || "–" : (model ?? "–")}</td>
                      <td className={tdClass}>{p.firewall === "1" ? tr("common.aan_2") : tr("common.uit")}</td>
                      <td className={tdClass + " text-right"}>
                        {edit && (
                          <ActionMenu
                            disabled={ctx.pending}
                            items={[
                              { label: tr("common.wijzigen"), onClick: () => setDialog({ kind: "net", key: k, isNew: false }) },
                              { label: tr("common.verwijderen"), onClick: () => void removeNet(k), danger: true },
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
      </Card>

      {dialog?.kind === "resources" && <ResourcesDialog ctx={ctx} onClose={close} />}
      {dialog?.kind === "resize" && <ResizeDialog ctx={ctx} disk={dialog.key} onClose={close} />}
      {dialog?.kind === "move" && <MoveDiskDialog ctx={ctx} disk={dialog.key} onClose={close} />}
      {dialog?.kind === "iso" && <IsoDialog ctx={ctx} disk={dialog.key} onClose={close} />}
      {dialog?.kind === "disk" && <AddDiskDialog ctx={ctx} onClose={close} />}
      {dialog?.kind === "net" && <NetDialog ctx={ctx} netKey={dialog.key} isNew={dialog.isNew} onClose={close} />}
      {dialog?.kind === "unused" && (
        <TypedConfirm
          title={tr("c.pve.guest.config.definitief_verwijderen", { key: dialog.key })}
          expect={String(ctx.vmid)}
          confirmLabel={tr("c.pve.guest.config.volume_verwijderen")}
          pending={ctx.pending}
          onClose={close}
          onConfirm={(typed) => {
            const call: PveCall =
              type === "qemu"
                ? { method: "set", path: `${ctx.path}/unlink`, params: { idlist: dialog.key, force: "1" }, confirm: typed }
                : { method: "set", path: `${ctx.path}/config`, params: { delete: dialog.key }, confirm: typed };
            void ctx.run(call).then((ok) => ok && close());
          }}
        >
          <p>
            {tr("c.pve.guest.config.het_volume")}{" "}<span className="font-mono">{volumeOf(cfg[dialog.key])}</span> {" "}{tr("c.pve.guest.config.wordt_van_de_storage_gewist")}</p>
        </TypedConfirm>
      )}
    </div>
  );
}

const nicModels = ["virtio", "e1000", "e1000e", "vmxnet3", "rtl8139"];

function Item({ label, value }: { label: string; value: string }) {
  return (
    <div>
      <dt className="text-xs text-slate-500">{label}</dt>
      <dd className="font-medium break-words">{value}</dd>
    </div>
  );
}

const cpuTypes = ["host", "x86-64-v2-AES", "x86-64-v3", "x86-64-v4", "kvm64", "qemu64"];

function ResourcesDialog({ ctx, onClose }: { ctx: GuestCtx; onClose: () => void }) {
  const cfg = ctx.config;
  const [memory, setMemory] = useState(String(cfg.memory ?? 512));
  const [balloon, setBalloon] = useState(cfg.balloon === undefined ? "" : String(cfg.balloon));
  const [cores, setCores] = useState(String(cfg.cores ?? (ctx.type === "qemu" ? 1 : "")));
  const [sockets, setSockets] = useState(String(cfg.sockets ?? 1));
  const [cpu, setCpu] = useState(String(cfg.cpu ?? ""));
  const [swap, setSwap] = useState(String(cfg.swap ?? 512));
  const [cpulimit, setCpulimit] = useState(String(cfg.cpulimit ?? ""));
  const int = (s: string) => /^\d+$/.test(s.trim());
  const error =
    !int(memory) || Number(memory) < 16
      ? tr("c.pve.guest.config.geef_het_geheugen_in_mib")
      : balloon && (!int(balloon) || Number(balloon) > Number(memory))
        ? tr("c.pve.guest.config.de_ballon_is_een_getal")
        : cores && (!int(cores) || Number(cores) < 1)
          ? tr("c.pve.guest.config.het_aantal_kernen_is_een")
          : ctx.type === "qemu" && (!int(sockets) || Number(sockets) < 1)
            ? tr("c.pve.guest.config.het_aantal_sockets_is_een")
            : ctx.type === "lxc" && !int(swap)
              ? tr("c.pve.guest.config.geef_de_swap_in_mib")
              : cpulimit && !/^\d+(\.\d+)?$/.test(cpulimit)
                ? tr("c.pve.guest.config.de_cpu_limiet_is_een")
                : null;
  const submit = () => {
    const params: Record<string, string> = { memory: memory.trim() };
    const del: string[] = [];
    if (ctx.type === "qemu") {
      if (balloon.trim()) params.balloon = balloon.trim();
      else if (cfg.balloon !== undefined) del.push("balloon");
      params.cores = cores.trim() || "1";
      params.sockets = sockets.trim();
      if (cpu) params.cpu = cpu;
      else if (cfg.cpu !== undefined) del.push("cpu");
    } else {
      params.swap = swap.trim();
      if (cores.trim()) params.cores = cores.trim();
      else if (cfg.cores !== undefined) del.push("cores");
      if (cpulimit.trim() && cpulimit.trim() !== "0") params.cpulimit = cpulimit.trim();
      else if (cfg.cpulimit !== undefined) del.push("cpulimit");
    }
    if (del.length) params.delete = del.join(",");
    void ctx.run({ method: "set", path: `${ctx.path}/config`, params }).then((ok) => ok && onClose());
  };
  return (
    <FormModal title={tr("c.pve.guest.config.processor_en_geheugen")} onClose={onClose} onSubmit={submit} submitLabel={tr("common.opslaan")} disabled={ctx.pending} error={error}>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("c.pve.guest.config.geheugen_mib")} htmlFor="r-mem">
          <Input id="r-mem" inputMode="numeric" value={memory} onChange={(e) => setMemory(e.target.value)} />
        </Field>
        {ctx.type === "qemu" ? (
          <>
            <Field label={tr("c.pve.guest.config.ballon_minimum_mib")} htmlFor="r-bal" hint={tr("c.pve.guest.config.leeg_standaard_0_ballon_uit")}>
              <Input id="r-bal" inputMode="numeric" value={balloon} onChange={(e) => setBalloon(e.target.value)} />
            </Field>
            <Field label={tr("c.pve.guest.config.sockets")} htmlFor="r-sock">
              <Input id="r-sock" inputMode="numeric" value={sockets} onChange={(e) => setSockets(e.target.value)} />
            </Field>
            <Field label={tr("c.pve.guest.config.kernen_per_socket")} htmlFor="r-cores">
              <Input id="r-cores" inputMode="numeric" value={cores} onChange={(e) => setCores(e.target.value)} />
            </Field>
            <Field label={tr("c.pve.guest.config.cpu_type")} htmlFor="r-cpu" hint={tr("c.pve.guest.config.host_is_het_snelst_maar")}>
              <Select id="r-cpu" value={cpu} onChange={(e) => setCpu(e.target.value)}>
                <option value="">{tr("c.pve.guest.config.standaard_kvm64")}</option>
                {[...new Set([...cpuTypes, ...(cpu && !cpuTypes.includes(cpu) ? [cpu] : [])])].map((c) => (
                  <option key={c}>{c}</option>
                ))}
              </Select>
            </Field>
          </>
        ) : (
          <>
            <Field label={tr("c.pve.guest.config.swap_mib")} htmlFor="r-swap">
              <Input id="r-swap" inputMode="numeric" value={swap} onChange={(e) => setSwap(e.target.value)} />
            </Field>
            <Field label={tr("c.pve.guest.config.kernen")} htmlFor="r-cores" hint={tr("c.pve.guest.config.leeg_alle_kernen_van_de")}>
              <Input id="r-cores" inputMode="numeric" value={cores} onChange={(e) => setCores(e.target.value)} />
            </Field>
            <Field label={tr("c.pve.guest.config.cpu_limiet")} htmlFor="r-lim" hint={tr("c.pve.guest.config.leeg_of_0_geen_limiet")}>
              <Input id="r-lim" inputMode="decimal" value={cpulimit} onChange={(e) => setCpulimit(e.target.value)} />
            </Field>
          </>
        )}
      </div>
      {ctx.running && <p className="text-xs text-slate-500">{tr("c.pve.guest.config.draait_de_gast_dan_werkt")}</p>}
    </FormModal>
  );
}

function ResizeDialog({ ctx, disk, onClose }: { ctx: GuestCtx; disk: string; onClose: () => void }) {
  const [add, setAdd] = useState("10");
  const now = sizeOf(ctx.config[disk]);
  const error = !/^\d+$/.test(add.trim()) || Number(add) < 1 ? tr("c.pve.guest.config.geef_het_aantal_gb_dat") : null;
  return (
    <FormModal
      title={tr("c.pve.guest.groter_maken", { name: disk })}
      onClose={onClose}
      submitLabel={tr("c.pve.guest.config.groter_maken")}
      disabled={ctx.pending}
      error={error}
      onSubmit={() => void ctx.run({ method: "set", path: `${ctx.path}/resize`, params: { disk, size: `+${add.trim()}G` } }).then((ok) => ok && onClose())}
    >
      <p className="text-sm">
        {tr("common.nu")}{" "}{now ? formatBytes(now) : tr("common.onbekend_2")}{tr("c.pve.guest.config.kleiner_maken_kan_niet_het")}{ctx.type === "qemu" ? tr("c.pve.guest.config.in_linux_growpart_en_resize2fs") : ""}.
      </p>
      <Field label={tr("c.pve.guest.config.erbij_gb")} htmlFor="rs-add">
        <Input id="rs-add" inputMode="numeric" value={add} onChange={(e) => setAdd(e.target.value)} autoFocus />
      </Field>
    </FormModal>
  );
}

function MoveDiskDialog({ ctx, disk, onClose }: { ctx: GuestCtx; disk: string; onClose: () => void }) {
  const bits = useNodeBits(ctx.dc.id, ctx.node);
  const cur = volumeOf(ctx.config[disk]).split(":")[0];
  const options = bits.storages.filter((s) => holds(s, ctx.type === "qemu" ? "images" : "rootdir") && s.storage !== cur);
  const [storage, setStorage] = useState("");
  const [del, setDel] = useState(true);
  const target = storage || options[0]?.storage || "";
  const ctRunning = ctx.type === "lxc" && ctx.running;
  const submit = () => {
    const call =
      ctx.type === "qemu"
        ? { path: `${ctx.path}/move_disk`, params: { disk, storage: target, ...(del ? { delete: "1" } : {}) } }
        : { path: `${ctx.path}/move_volume`, params: { volume: disk, storage: target, ...(del ? { delete: "1" } : {}) } };
    void ctx.run({ method: "create", ...call }).then((ok) => ok && onClose());
  };
  return (
    <FormModal
      title={tr("c.pve.guest.config.naar_andere_storage_2", { disk })}
      onClose={onClose}
      onSubmit={submit}
      submitLabel={tr("c.pve.guest.config.verplaatsen")}
      disabled={ctx.pending || !target}
      error={ctRunning ? tr("c.pve.guest.config.een_ct_moet_uit_staan") : options.length === 0 ? tr("c.pve.guest.config.geen_andere_storage_op_deze") : null}
    >
      <p className="text-sm">
        {tr("c.pve.guest.config.nu_op")}{" "}<span className="font-mono">{cur}</span>.{ctx.type === "qemu" && ctx.running ? tr("c.pve.guest.config.dat_kan_terwijl_de_vm") : ""}
      </p>
      <Field label={tr("common.naar")} htmlFor="mv-st">
        <Select id="mv-st" value={target} onChange={(e) => setStorage(e.target.value)}>
          {options.map((s) => (
            <option key={s.storage} value={s.storage}>
              {s.storage} ({s.type}
              {s.avail ? tr("common.f.komma_vrij", { v: formatBytes(s.avail) }) : ""})
            </option>
          ))}
        </Select>
      </Field>
      <Check id="mv-del" checked={del} onChange={setDel}>
        {tr("c.pve.guest.config.het_oude_volume_daarna_weghalen")}</Check>
    </FormModal>
  );
}

function IsoDialog({ ctx, disk, onClose }: { ctx: GuestCtx; disk: string; onClose: () => void }) {
  const bits = useNodeBits(ctx.dc.id, ctx.node);
  const [iso, setIso] = useState("");
  const set = (vol: string) => void ctx.run({ method: "set", path: `${ctx.path}/config`, params: { [disk]: `${vol},media=cdrom` } }).then((ok) => ok && onClose());
  return (
    <FormModal title={tr("c.pve.guest.config.iso_in", { disk })} onClose={onClose} onSubmit={() => set(iso)} submitLabel={tr("c.pve.guest.config.plaatsen")} disabled={ctx.pending || !iso}>
      <Field label="ISO" htmlFor="iso-pick">
        <VolumePicker dc={ctx.dc.id} node={ctx.node} storages={bits.storages} content="iso" value={iso} onChange={setIso} id="iso-pick" empty={tr("c.pve.guest.config.geen_iso_s_op_deze")} />
      </Field>
      <Button type="button" variant="ghost" disabled={ctx.pending} onClick={() => set("none")}>
        {tr("c.pve.guest.config.station_leegmaken")}</Button>
    </FormModal>
  );
}

function AddDiskDialog({ ctx, onClose }: { ctx: GuestCtx; onClose: () => void }) {
  const bits = useNodeBits(ctx.dc.id, ctx.node);
  const options = bits.storages.filter((s) => holds(s, ctx.type === "qemu" ? "images" : "rootdir"));
  const [storage, setStorage] = useState("");
  const [size, setSize] = useState("32");
  const [bus, setBus] = useState("scsi");
  const [mp, setMp] = useState("/data");
  const [discard, setDiscard] = useState(true);
  const target = storage || options[0]?.storage || "";
  const key = ctx.type === "qemu" ? `${bus}${freeIndex(ctx.config, bus)}` : `mp${freeIndex(ctx.config, "mp", 255)}`;
  const error =
    !/^\d+$/.test(size.trim()) || Number(size) < 1
      ? tr("c.pve.guest.config.geef_de_grootte_in_gb")
      : ctx.type === "lxc" && !/^\/[\w./-]+$/.test(mp.trim())
        ? tr("c.pve.guest.config.geef_een_absoluut_pad_in")
        : options.length === 0
          ? tr("c.pve.guest.config.geen_storage_op_deze_host")
          : null;
  const submit = () => {
    let value = `${target}:${size.trim()}`;
    if (ctx.type === "qemu") {
      if (discard) value += ",discard=on";
      if (bus === "scsi" && String(ctx.config.scsihw ?? "").includes("single")) value += ",iothread=1";
      if (bus === "scsi" || bus === "sata") value += ",ssd=1";
    } else value += `,mp=${mp.trim()},backup=1`;
    void ctx.run({ method: "set", path: `${ctx.path}/config`, params: { [key]: value } }).then((ok) => ok && onClose());
  };
  return (
    <FormModal title={tr("c.pve.guest.config.schijf_toevoegen")} onClose={onClose} onSubmit={submit} submitLabel={tr("c.pve.guest.config.toevoegen", { key })} disabled={ctx.pending || !target} error={error}>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("common.storage")} htmlFor="ad-st">
          <Select id="ad-st" value={target} onChange={(e) => setStorage(e.target.value)}>
            {options.map((s) => (
              <option key={s.storage} value={s.storage}>
                {s.storage}
                {s.avail ? tr("common.f.vrij_haakjes", { v: formatBytes(s.avail) }) : ""}
              </option>
            ))}
          </Select>
        </Field>
        <Field label={tr("c.pve.guest.config.grootte_gb")} htmlFor="ad-size">
          <Input id="ad-size" inputMode="numeric" value={size} onChange={(e) => setSize(e.target.value)} />
        </Field>
        {ctx.type === "qemu" ? (
          <Field label={tr("c.pve.guest.config.bus")} htmlFor="ad-bus">
            <Select id="ad-bus" value={bus} onChange={(e) => setBus(e.target.value)}>
              <option value="scsi">{tr("c.pve.guest.config.scsi_aanbevolen")}</option>
              <option value="virtio">{tr("c.pve.guest.config.virtio_block")}</option>
              <option value="sata">SATA</option>
            </Select>
          </Field>
        ) : (
          <Field label={tr("c.pve.guest.config.pad_in_de_ct")} htmlFor="ad-mp">
            <Input id="ad-mp" value={mp} onChange={(e) => setMp(e.target.value)} />
          </Field>
        )}
      </div>
      {ctx.type === "qemu" && (
        <Check id="ad-discard" checked={discard} onChange={setDiscard}>
          {tr("c.pve.guest.config.discard_aan_vrije_ruimte_teruggeven")}</Check>
      )}
    </FormModal>
  );
}

function NetDialog({ ctx, netKey, isNew, onClose }: { ctx: GuestCtx; netKey: string; isNew: boolean; onClose: () => void }) {
  const bits = useNodeBits(ctx.dc.id, ctx.node);
  const orig = parseProps(isNew ? "" : ctx.config[netKey]);
  const origModel = Object.keys(orig).find((x) => nicModels.includes(x));
  const [model, setModel] = useState(origModel ?? "virtio");
  const [bridge, setBridge] = useState(orig.bridge ?? "");
  const [tag, setTag] = useState(orig.tag ?? "");
  const [fw, setFw] = useState(isNew ? true : orig.firewall === "1");
  const [name, setName] = useState(orig.name ?? `eth${netKey.slice(3)}`);
  const [ip, setIP] = useState(orig.ip && orig.ip !== "dhcp" ? orig.ip : "");
  const [gw, setGW] = useState(orig.gw ?? "");
  const br = bridge || bits.bridges[0]?.iface || "vmbr0";
  const error =
    tag && (!/^\d+$/.test(tag) || Number(tag) < 1 || Number(tag) > 4094)
      ? tr("c.pve.guest.config.een_vlan_ligt_tussen_1")
      : ctx.type === "lxc" && !/^[a-z][a-z0-9]{0,14}$/.test(name)
        ? tr("c.pve.guest.config.geef_een_naam_voor_de")
        : ctx.type === "lxc" && ip
          ? checkAddress(ip, gw)
          : null;
  const submit = () => {
    const p: Record<string, string> = { ...orig };
    if (ctx.type === "qemu") {
      const mac = origModel ? orig[origModel] : "";
      if (origModel) delete p[origModel];
      const rest = Object.fromEntries(Object.entries(p).filter(([k]) => k !== ""));
      const head = mac ? `${model}=${mac}` : model;
      Object.assign(rest, { bridge: br, tag, firewall: fw ? "1" : "" });
      const value = [head, ...Object.entries(rest).filter(([, v]) => v !== "").map(([k, v]) => `${k}=${v}`)].join(",");
      void ctx.run({ method: "set", path: `${ctx.path}/config`, params: { [netKey]: value } }).then((ok) => ok && onClose());
      return;
    }
    Object.assign(p, { name, bridge: br, tag, firewall: fw ? "1" : "", ip: ip ? ip.trim() : "dhcp", gw: ip ? gw.trim() || firstHost(ip) : "" });
    if (!p.type) p.type = "veth";
    void ctx.run({ method: "set", path: `${ctx.path}/config`, params: { [netKey]: joinProps(p) } }).then((ok) => ok && onClose());
  };
  return (
    <FormModal title={isNew ? tr("c.pve.guest.config.netwerkkaart_toevoegen_2", { netKey }) : tr("common.f.wijzigen", { name: netKey })} onClose={onClose} onSubmit={submit} submitLabel={tr("common.opslaan")} disabled={ctx.pending} error={error}>
      <div className="grid gap-3 sm:grid-cols-2">
        {ctx.type === "qemu" ? (
          <Field label={tr("common.model")} htmlFor="nd-model">
            <Select id="nd-model" value={model} onChange={(e) => setModel(e.target.value)}>
              {nicModels.map((m) => (
                <option key={m}>{m}</option>
              ))}
            </Select>
          </Field>
        ) : (
          <Field label={tr("c.pve.guest.config.naam_in_de_ct")} htmlFor="nd-name">
            <Input id="nd-name" value={name} onChange={(e) => setName(e.target.value)} />
          </Field>
        )}
        <Field label={tr("common.bridge")} htmlFor="nd-br">
          <Select id="nd-br" value={br} onChange={(e) => setBridge(e.target.value)}>
            {[...new Set([br, ...bits.bridges.map((b) => b.iface)])].map((b) => (
              <option key={b}>{b}</option>
            ))}
          </Select>
        </Field>
        <Field label="VLAN" htmlFor="nd-tag" hint={tr("c.pve.guest.config.leeg_geen_tag")}>
          <Input id="nd-tag" inputMode="numeric" value={tag} onChange={(e) => setTag(e.target.value.replace(/\D/g, ""))} />
        </Field>
        {ctx.type === "lxc" && (
          <>
            <Field label={tr("common.adres")} htmlFor="nd-ip" hint={tr("c.pve.guest.config.leeg_dhcp")}>
              <Input id="nd-ip" value={ip} onChange={(e) => setIP(e.target.value)} placeholder="192.0.2.11/24" />
            </Field>
            <Field label={tr("common.gateway")} htmlFor="nd-gw" hint={tr("c.pve.guest.config.leeg_het_eerste_adres_van")}>
              <Input id="nd-gw" value={gw} onChange={(e) => setGW(e.target.value)} placeholder={ip ? firstHost(ip) : ""} />
            </Field>
          </>
        )}
      </div>
      <Check id="nd-fw" checked={fw} onChange={setFw}>
        {tr("c.pve.guest.config.proxmox_firewall_op_deze_kaart")}</Check>
    </FormModal>
  );
}

// --- Cloud-init ---

export function CloudInitTab({ ctx }: { ctx: GuestCtx }) {
  const cfg = ctx.config;
  const ip0 = parseProps(cfg.ipconfig0);
  const [user, setUser] = useState(String(cfg.ciuser ?? ""));
  const [password, setPassword] = useState("");
  const [keys, setKeys] = useState(() => {
    try {
      return decodeURIComponent(String(cfg.sshkeys ?? "")).trim();
    } catch {
      return "";
    }
  });
  const [ip, setIP] = useState(ip0.ip && ip0.ip !== "dhcp" ? ip0.ip : "");
  const [gw, setGW] = useState(ip0.gw ?? "");
  const [dns, setDns] = useState(String(cfg.nameserver ?? ""));
  const [search, setSearch] = useState(String(cfg.searchdomain ?? ""));
  const [saved, setSaved] = useState(false);
  const error = ip ? checkAddress(ip, gw) : dns && !/^[\d.:a-fA-F ]+$/.test(dns) ? tr("c.pve.guest.config.de_dns_servers_zijn_ip") : null;
  const save = async () => {
    const params: Record<string, string> = {};
    const del: string[] = [];
    const put = (k: string, v: string) => {
      if (v) params[k] = v;
      else if (cfg[k] !== undefined) del.push(k);
    };
    put("ciuser", user.trim());
    if (password) params.cipassword = password;
    put("sshkeys", keys.trim() ? encodeURIComponent(keys.trim() + "\n") : "");
    params.ipconfig0 = ip ? `ip=${ip.trim()},gw=${gw.trim() || firstHost(ip)}` : "ip=dhcp";
    put("nameserver", dns.trim());
    put("searchdomain", search.trim());
    if (del.length) params.delete = del.join(",");
    const ok = await ctx.run({ method: "set", path: `${ctx.path}/config`, params });
    if (ok) {
      setPassword("");
      setSaved(true);
    }
  };
  return (
    <Card title={tr("common.cloud_init")}>
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault();
          if (!error) void save();
        }}
      >
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={tr("common.gebruiker")} htmlFor="ci-user">
            <Input id="ci-user" value={user} onChange={(e) => setUser(e.target.value)} autoComplete="off" disabled={!ctx.isAdmin} />
          </Field>
          <Field label={tr("common.wachtwoord")} htmlFor="ci-pw" hint={cfg.cipassword ? tr("c.pve.guest.config.er_is_een_wachtwoord_ingesteld") : tr("c.pve.guest.config.leeg_geen_wachtwoord_alleen_sleutels")}>
            <Input id="ci-pw" type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="new-password" disabled={!ctx.isAdmin} />
          </Field>
          <Field label={tr("common.adres")} htmlFor="ci-ip" hint={tr("c.pve.guest.config.leeg_dhcp")}>
            <Input id="ci-ip" value={ip} onChange={(e) => setIP(e.target.value)} placeholder="192.0.2.11/24" disabled={!ctx.isAdmin} />
          </Field>
          <Field label={tr("common.gateway")} htmlFor="ci-gw" hint={tr("c.pve.guest.config.leeg_het_eerste_adres_van")}>
            <Input id="ci-gw" value={gw} onChange={(e) => setGW(e.target.value)} placeholder={ip ? firstHost(ip) : ""} disabled={!ctx.isAdmin} />
          </Field>
          <Field label={tr("common.dns_servers")} htmlFor="ci-dns" hint={tr("c.pve.guest.config.leeg_zoals_de_host")}>
            <Input id="ci-dns" value={dns} onChange={(e) => setDns(e.target.value)} disabled={!ctx.isAdmin} />
          </Field>
          <Field label={tr("c.pve.guest.config.zoekdomein")} htmlFor="ci-search">
            <Input id="ci-search" value={search} onChange={(e) => setSearch(e.target.value)} disabled={!ctx.isAdmin} />
          </Field>
        </div>
        <Field label={tr("common.ssh_sleutels")} htmlFor="ci-keys" hint={tr("c.pve.guest.config.een_publieke_sleutel_per_regel")}>
          <Textarea id="ci-keys" rows={3} value={keys} onChange={(e) => setKeys(e.target.value)} className="font-mono text-xs" disabled={!ctx.isAdmin} />
        </Field>
        {error && <Alert>{error}</Alert>}
        {saved && (
          <Alert kind="info">
            {tr("c.pve.guest.config.opgeslagen_cloud_init_past_het")}</Alert>
        )}
        {ctx.isAdmin && (
          <div className="flex flex-wrap justify-end gap-2">
            <Button
              type="button"
              variant="secondary"
              disabled={ctx.pending}
              onClick={() => void ctx.run({ method: "set", path: `${ctx.path}/cloudinit` })}
              title={tr("c.pve.guest.config.maakt_de_cloud_init_schijf")}
            >
              {tr("c.pve.guest.config.cloud_init_schijf_opnieuw_maken")}</Button>
            <Button type="submit" disabled={ctx.pending || !!error}>
              {tr("common.opslaan")}</Button>
          </div>
        )}
      </form>
    </Card>
  );
}

// --- Opties ---

export function OptionsTab({ ctx }: { ctx: GuestCtx }) {
  const cfg = ctx.config;
  const nameKey = ctx.type === "qemu" ? "name" : "hostname";
  const startup = parseProps(cfg.startup);
  const [name, setName] = useState(String(cfg[nameKey] ?? ""));
  const [description, setDescription] = useState(String(cfg.description ?? ""));
  const [tags, setTags] = useState(splitTags(String(cfg.tags ?? "")).join(", "));
  const [onboot, setOnboot] = useState(cfg.onboot === 1 || cfg.onboot === "1");
  const [protection, setProtection] = useState(cfg.protection === 1 || cfg.protection === "1");
  const [order, setOrder] = useState(startup.order ?? "");
  const [up, setUp] = useState(startup.up ?? "");
  const [down, setDown] = useState(startup.down ?? "");
  const [agent, setAgent] = useState(parseProps(cfg.agent)[""] === "1" || parseProps(cfg.agent).enabled === "1");
  const tagList = splitTags(tags);
  const error = !/^[A-Za-z0-9]([A-Za-z0-9.-]{0,62})$/.test(name.trim())
    ? tr("c.pve.guest.config.de_naam_mag_letters_cijfers")
    : tagList.some((t) => !/^[a-z0-9_][a-z0-9_.+-]{0,63}$/i.test(t))
      ? tr("c.pve.guest.config.tags_zijn_woorden_met_letters")
      : [order, up, down].some((x) => x && !/^\d+$/.test(x))
        ? tr("c.pve.guest.config.volgorde_en_wachttijden_zijn_getallen")
        : null;
  const save = () => {
    const params: Record<string, string> = { [nameKey]: name.trim(), onboot: onboot ? "1" : "0", protection: protection ? "1" : "0" };
    const del: string[] = [];
    if (description.trim()) params.description = description;
    else if (cfg.description !== undefined) del.push("description");
    if (tagList.length) params.tags = tagList.join(";");
    else if (cfg.tags !== undefined) del.push("tags");
    const st = joinProps({ order, up, down });
    if (st) params.startup = st;
    else if (cfg.startup !== undefined) del.push("startup");
    if (ctx.type === "qemu") {
      const a = parseProps(cfg.agent);
      delete a[""];
      a.enabled = agent ? "1" : "0";
      params.agent = joinProps(a);
    }
    if (del.length) params.delete = del.join(",");
    void ctx.run({ method: "set", path: `${ctx.path}/config`, params });
  };
  const off = !ctx.isAdmin;
  return (
    <Card title={tr("common.opties")}>
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault();
          if (!error) save();
        }}
      >
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={ctx.type === "qemu" ? tr("common.naam") : tr("c.pve.guest.config.hostnaam")} htmlFor="op-name">
            <Input id="op-name" value={name} onChange={(e) => setName(e.target.value)} disabled={off} />
          </Field>
          <Field label={tr("common.tags")} htmlFor="op-tags" hint={tr("c.pve.guest.config.met_komma_s_ertussen")}>
            <Input id="op-tags" value={tags} onChange={(e) => setTags(e.target.value)} disabled={off} />
          </Field>
          <Field label={tr("c.pve.guest.config.startvolgorde")} htmlFor="op-order" hint={tr("c.pve.guest.config.lager_start_eerder_leeg_na")}>
            <Input id="op-order" inputMode="numeric" value={order} onChange={(e) => setOrder(e.target.value)} disabled={off} />
          </Field>
          <div className="grid grid-cols-2 gap-3">
            <Field label={tr("c.pve.guest.config.wacht_na_start_s")} htmlFor="op-up">
              <Input id="op-up" inputMode="numeric" value={up} onChange={(e) => setUp(e.target.value)} disabled={off} />
            </Field>
            <Field label={tr("c.pve.guest.config.wacht_bij_stoppen_s")} htmlFor="op-down">
              <Input id="op-down" inputMode="numeric" value={down} onChange={(e) => setDown(e.target.value)} disabled={off} />
            </Field>
          </div>
        </div>
        <Field label={tr("common.notities")} htmlFor="op-desc" hint={tr("c.pve.guest.config.verschijnt_ook_in_de_proxmox")}>
          <Textarea id="op-desc" rows={4} value={description} onChange={(e) => setDescription(e.target.value)} disabled={off} />
        </Field>
        <div className="space-y-2">
          <Check id="op-onboot" checked={onboot} onChange={(v) => !off && setOnboot(v)}>
            {tr("c.pve.guest.config.starten_als_de_host_opstart")}</Check>
          <Check id="op-prot" checked={protection} onChange={(v) => !off && setProtection(v)}>
            {tr("c.pve.guest.config.beveiligd_niet_te_verwijderen_en")}</Check>
          {ctx.type === "qemu" && (
            <Check id="op-agent" checked={agent} onChange={(v) => !off && setAgent(v)}>
              {tr("c.pve.guest.config.qemu_guest_agent_voor_ip")}</Check>
          )}
        </div>
        {error && <Alert>{error}</Alert>}
        {ctx.isAdmin && (
          <div className="flex justify-end">
            <Button type="submit" disabled={ctx.pending || !!error}>
              {tr("common.opslaan")}</Button>
          </div>
        )}
      </form>
    </Card>
  );
}
