"use client";

import { useState } from "react";
import type { GuestCtx } from "@/app/(app)/proxmox/gast/page";
import { formatBytes } from "@/components/inventory/bits";
import { holds, useNodeBits } from "@/components/pve/CreateGuest";
import { Check, FormModal } from "@/components/pve/guest/common";
import { Alert, Field, Input, Select } from "@/components/ui";
import { usePveGet } from "@/lib/pve";
import { tr } from "@/lib/tr";

type MigratePre = {
  running?: number | boolean;
  allowed_nodes?: string[];
  not_allowed_nodes?: Record<string, { unavailable_storages?: string[]; blocking_ha_resources?: unknown[] }>;
  local_disks?: { volid: string; size?: number; cdrom?: number; is_unused?: number }[];
  local_resources?: string[];
  "mapped-resources"?: string[];
};

// MigrateDialog verhuist een gast naar een andere host van hetzelfde cluster.
export function MigrateDialog({ ctx, onClose }: { ctx: GuestCtx; onClose: () => void }) {
  const isVM = ctx.type === "qemu";
  const pre = usePveGet<MigratePre>(ctx.dc.id, `${ctx.path}/migrate`, { enabled: isVM, refetch: false });
  const others = ctx.dc.hosts.filter((h) => h.pve_node !== ctx.node);
  const allowed = isVM && pre.data?.allowed_nodes ? others.filter((h) => pre.data?.allowed_nodes?.includes(h.pve_node)) : others;
  const [target, setTarget] = useState("");
  const t = target || allowed.find((h) => h.online)?.pve_node || "";
  const bits = useNodeBits(ctx.dc.id, t);
  const [storage, setStorage] = useState("");
  const [restart, setRestart] = useState(true);
  const localDisks = (pre.data?.local_disks ?? []).filter((d) => !d.cdrom);
  const local = pre.data?.local_resources ?? [];
  const blocked = t ? pre.data?.not_allowed_nodes?.[t] : undefined;
  const store = bits.storages.filter((s) => holds(s, isVM ? "images" : "rootdir"));

  const error =
    local.length > 0
      ? tr("c.pve.guest.move.deze_vm_gebruikt_hardware_van", { local: local.join(", ") })
      : !t
        ? tr("c.pve.guest.move.geen_andere_host_in_dit")
      : blocked?.unavailable_storages?.length && !storage
        ? tr("c.pve.guest.move.op_ontbreekt_storage_kies_een", { v: t, unavailable_storages: blocked.unavailable_storages.join(", ") })
        : !isVM && ctx.running && !restart
          ? tr("c.pve.guest.move.een_draaiende_ct_kan_alleen")
          : null;

  const submit = () => {
    const params: Record<string, string> = { target: t };
    if (isVM) {
      if (ctx.running) params.online = "1";
      if (localDisks.length > 0) params["with-local-disks"] = "1";
      if (storage) params.targetstorage = storage;
    } else {
      if (ctx.running) {
        params.restart = "1";
        params.timeout = "120";
      }
      if (storage) params["target-storage"] = storage;
    }
    void ctx.run({ method: "create", path: `${ctx.path}/migrate`, params }).then((ok) => ok && onClose());
  };

  return (
    <FormModal title={tr("c.pve.guest.move.naar_een_andere_host_verhuizen")} onClose={onClose} onSubmit={submit} submitLabel={tr("common.verhuizen")} disabled={ctx.pending || pre.isLoading} error={error}>
      <Field label={tr("common.naar_host")} htmlFor="mg-target">
        <Select id="mg-target" value={t} onChange={(e) => setTarget(e.target.value)}>
          {others.map((h) => (
            <option key={h.pve_node} value={h.pve_node} disabled={!h.online || !allowed.includes(h)}>
              {h.pve_node}
              {!h.online ? " (offline)" : !allowed.includes(h) ? tr("c.pve.guest.move.kan_niet") : ""}
            </option>
          ))}
        </Select>
      </Field>
      {(localDisks.length > 0 || !isVM) && (
        <Field label={tr("c.pve.guest.move.storage_op_de_doelhost")} htmlFor="mg-st" hint={tr("c.pve.guest.move.leeg_dezelfde_storage_naam_als")}>
          <Select id="mg-st" value={storage} onChange={(e) => setStorage(e.target.value)}>
            <option value="">{tr("c.pve.guest.move.zelfde_als_nu")}</option>
            {store.map((s) => (
              <option key={s.storage} value={s.storage}>
                {s.storage}
                {s.avail ? tr("common.f.vrij_haakjes", { v: formatBytes(s.avail) }) : ""}
              </option>
            ))}
          </Select>
        </Field>
      )}
      {isVM && localDisks.length > 0 && (
        <Alert kind="info">
          {localDisks.length === 1 ? tr("c.pve.guest.move.een_lokale_schijf_wordt") : tr("c.pve.guest.move.lokale_schijven_worden", { count: localDisks.length })} {" "}{tr("c.pve.guest.move.mee_gekopieerd_dat_kan_even", { formatBytes: formatBytes(localDisks.reduce((a, d) => a + (d.size ?? 0), 0)) })}</Alert>
      )}
      {isVM && ctx.running && local.length === 0 && <p className="text-sm text-slate-500">{tr("c.pve.guest.move.de_vm_blijft_draaien_tijdens")}</p>}
      {!isVM && ctx.running && (
        <Check id="mg-restart" checked={restart} onChange={setRestart}>
          {tr("c.pve.guest.move.de_ct_kort_stoppen_en")}</Check>
      )}
    </FormModal>
  );
}

// CloneDialog maakt een kopie, volledig of gekoppeld (alleen van een template).
export function CloneDialog({ ctx, name, onClose }: { ctx: GuestCtx; name: string; onClose: () => void }) {
  const template = ctx.config.template === 1 || ctx.config.template === "1";
  const nextid = usePveGet<string | number>(ctx.dc.id, "/cluster/nextid", { refetch: false });
  const [typedId, setNewid] = useState<string | null>(null);
  const newid = typedId ?? (nextid.data !== undefined ? String(nextid.data) : "");
  const [newName, setNewName] = useState(name ? `${name}-${tr("c.pve.guest.kopie")}` : "");
  const [target, setTarget] = useState(ctx.node);
  const [full, setFull] = useState(!template);
  const [storage, setStorage] = useState("");
  const bits = useNodeBits(ctx.dc.id, target);
  const store = bits.storages.filter((s) => holds(s, ctx.type === "qemu" ? "images" : "rootdir"));
  const error = !/^\d+$/.test(newid) || Number(newid) < 100
    ? tr("c.pve.guest.move.het_nieuwe_id_is_een")
    : !/^[A-Za-z0-9]([A-Za-z0-9.-]{0,62})$/.test(newName.trim())
      ? tr("c.pve.guest.move.geef_een_naam_letters_cijfers")
      : !full && target !== ctx.node
        ? tr("c.pve.guest.move.een_gekoppelde_kloon_blijft_op")
        : ctx.running && ctx.type === "lxc"
          ? tr("c.pve.guest.move.een_draaiende_ct_kan_proxmox")
          : null;
  const submit = () => {
    const params: Record<string, string> = { newid, [ctx.type === "qemu" ? "name" : "hostname"]: newName.trim(), full: full ? "1" : "0" };
    if (target !== ctx.node) params.target = target;
    if (full && storage) params.storage = storage;
    void ctx.run({ method: "create", path: `${ctx.path}/clone`, params }).then((ok) => ok && onClose());
  };
  return (
    <FormModal title={tr("c.pve.guest.move.klonen")} onClose={onClose} onSubmit={submit} submitLabel={tr("c.pve.guest.move.klonen")} disabled={ctx.pending} error={error}>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("c.pve.guest.move.nieuw_id")} htmlFor="cl-id">
          <Input id="cl-id" inputMode="numeric" value={newid} onChange={(e) => setNewid(e.target.value)} />
        </Field>
        <Field label={tr("common.naam")} htmlFor="cl-name">
          <Input id="cl-name" value={newName} onChange={(e) => setNewName(e.target.value)} />
        </Field>
        <Field label={tr("common.host")} htmlFor="cl-node">
          <Select id="cl-node" value={target} onChange={(e) => setTarget(e.target.value)}>
            {ctx.dc.hosts.map((h) => (
              <option key={h.pve_node} value={h.pve_node} disabled={!h.online}>
                {h.pve_node}
                {!h.online ? " (offline)" : ""}
              </option>
            ))}
          </Select>
        </Field>
        {full && (
          <Field label={tr("common.storage")} htmlFor="cl-st" hint={tr("c.pve.guest.move.leeg_dezelfde_als_de_bron")}>
            <Select id="cl-st" value={storage} onChange={(e) => setStorage(e.target.value)}>
              <option value="">{tr("c.pve.guest.move.zelfde_als_de_bron")}</option>
              {store.map((s) => (
                <option key={s.storage} value={s.storage}>
                  {s.storage}
                  {s.avail ? tr("common.f.vrij_haakjes", { v: formatBytes(s.avail) }) : ""}
                </option>
              ))}
            </Select>
          </Field>
        )}
      </div>
      {template && (
        <Check id="cl-full" checked={full} onChange={setFull}>
          {tr("c.pve.guest.move.volledige_kopie_los_van_de")}</Check>
      )}
    </FormModal>
  );
}
