"use client";

import Link from "next/link";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { Modal } from "@/components/Modal";
import { RestartService } from "@/components/RestartService";
import { Alert, Button, Field, Input, Select } from "@/components/ui";
import { api, unwrap } from "@/lib/api/client";
import { useIsAdmin } from "@/lib/inventory";
import { useVmAction } from "@/lib/proxmox";
import { useServiceDown, type ServiceDownItem } from "@/lib/servicedown";
import { tr } from "@/lib/tr";

// ServiceDownBanner is de rode balk bovenaan het overzicht (testronde
// 30/11): alleen wat echt plat ligt, zodat het niet tussen de rest
// verdrinkt. Een container met onboot=1 die uit staat, krijgt een knop
// Starten (met bevestiging).
//
// Review 20/12: a guest that is off on purpose gets "Off on purpose" (turns
// Start at boot off in Proxmox), and every line can be muted until a set
// time with a reason; muted lines are listed under Snoozed in What should I
// do, where they can be brought back.
export function ServiceDownBanner() {
  const q = useServiceDown();
  const items = q.data ?? [];
  if (items.length === 0) return null;
  return (
    <div
      role="alert"
      className="rounded-lg border-2 border-red-600 bg-red-50 p-4 text-red-900 dark:border-red-500 dark:bg-red-950/60 dark:text-red-100"
    >
      <h2 className="text-base font-semibold">{tr("c.servicedownbanner.dienst_plat", { count: items.length })}</h2>
      <ul className="mt-2 space-y-2 text-sm">
        {items.map((it) => (
          <Row key={it.key} it={it} />
        ))}
      </ul>
    </div>
  );
}

function Row({ it }: { it: ServiceDownItem }) {
  const isAdmin = useIsAdmin();
  const start = useVmAction();
  const qc = useQueryClient();
  const [msg, setMsg] = useState<string | null>(null);
  const [restart, setRestart] = useState(false);
  const [mute, setMute] = useState(false);
  const g = it.guest;
  const m = it.mount;
  const onStart = async () => {
    if (!g) return;
    const what = g.type === "lxc" ? "container" : "VM";
    const ok = await askConfirm(
      tr("c.servicedownbanner.starten_op", { what, name: g.name, vmid: g.vmid, host: g.host }),
      {
        title: tr("common.starten"),
        confirmLabel: tr("common.starten"),
        what: tr("c.servicedownbanner.proxmox_start_de_staat_hij", { what }),
        undo: tr("c.servicedownbanner.je_kunt_hem_daarna_weer"),
      },
    );
    if (!ok) return;
    start.mutate(
      { proxmoxId: g.connection_id, vmid: g.vmid, body: { action: "start" } },
      {
        onSuccess: () => {
          setMsg(
            tr("c.servicedownbanner.start_aangevraagd_de_balk_verdwijnt"),
          );
          void qc.invalidateQueries({ queryKey: ["service-down"] });
        },
        onError: (e) => setMsg(String(e)),
      },
    );
  };
  const onOffOnPurpose = async () => {
    if (!g) return;
    const what = g.type === "lxc" ? "container" : "VM";
    const ok = await askConfirm(
      tr("c.servicedownbanner.bewust_uit_vraag", { what, name: g.name, vmid: g.vmid }),
      {
        title: tr("c.servicedownbanner.bewust_uit"),
        confirmLabel: tr("c.servicedownbanner.bewust_uit"),
        what: tr("c.servicedownbanner.bewust_uit_wat", { what }),
        undo: tr("c.servicedownbanner.bewust_uit_undo"),
      },
    );
    if (!ok) return;
    start.mutate(
      { proxmoxId: g.connection_id, vmid: g.vmid, body: { action: "onboot_off" } },
      {
        onSuccess: () => {
          setMsg(tr("c.servicedownbanner.bewust_uit_aangevraagd"));
          void qc.invalidateQueries({ queryKey: ["service-down"] });
        },
        onError: (e) => setMsg(String(e)),
      },
    );
  };
  return (
    <li className="flex flex-wrap items-center gap-x-3 gap-y-1">
      <span className="font-medium">{it.title}</span>
      {it.lab && (
        <span className="rounded bg-red-200 px-1.5 text-xs dark:bg-red-900">
          {tr("c.servicedownbanner.lab")}</span>
      )}
      {it.detail && <span className="text-xs opacity-80">{it.detail}</span>}
      <span className="ml-auto flex gap-2">
        {g && isAdmin && (
          <button
            type="button"
            disabled={start.isPending}
            onClick={onStart}
            className="rounded-md bg-red-700 px-2.5 py-1 text-xs font-medium text-white hover:bg-red-800 disabled:opacity-60"
          >
            {tr("common.starten")}</button>
        )}
        {g && isAdmin && (
          <button
            type="button"
            disabled={start.isPending}
            onClick={onOffOnPurpose}
            title={tr("c.servicedownbanner.bewust_uit_titel")}
            className="rounded-md border border-red-400 px-2.5 py-1 text-xs font-medium hover:bg-red-100 disabled:opacity-60 dark:hover:bg-red-900"
          >
            {tr("c.servicedownbanner.bewust_uit")}</button>
        )}
        {isAdmin && (
          <button
            type="button"
            onClick={() => setMute(true)}
            className="rounded-md border border-red-400 px-2.5 py-1 text-xs font-medium hover:bg-red-100 dark:hover:bg-red-900"
          >
            {tr("c.servicedownbanner.dempen_tot")}</button>
        )}
        {m?.unit && isAdmin && (
          <button
            type="button"
            onClick={() => setRestart(true)}
            title={tr("c.servicedownbanner.herstart_de_dienst_die_de")}
            className="rounded-md bg-red-700 px-2.5 py-1 text-xs font-medium text-white hover:bg-red-800"
          >
            {tr("c.servicedownbanner.mount_herstarten")}</button>
        )}
        <Link
          href={it.href}
          className="rounded-md border border-red-400 px-2.5 py-1 text-xs font-medium hover:bg-red-100 dark:hover:bg-red-900"
        >
          {tr("common.bekijken_2")}</Link>
      </span>
      {msg && <span className="w-full text-xs">{msg}</span>}
      {restart && m?.unit && <RestartService unit={m.unit} nodeIds={[m.node_id]} onClose={() => setRestart(false)} />}
      {mute && <MuteModal it={it} onClose={() => setMute(false)} />}
    </li>
  );
}

const muteChoices = [
  { hours: 4, key: "c.servicedownbanner.n4_uur" },
  { hours: 24, key: "c.servicedownbanner.n1_dag" },
  { hours: 72, key: "c.servicedownbanner.n3_dagen" },
  { hours: 168, key: "c.servicedownbanner.n1_week" },
  { hours: 720, key: "c.servicedownbanner.n30_dagen" },
] as const;

// MuteModal mutes one line of Service down until a set time, with a reason.
function MuteModal({ it, onClose }: { it: ServiceDownItem; onClose: () => void }) {
  const qc = useQueryClient();
  const [hours, setHours] = useState<number>(24);
  const [reason, setReason] = useState("");
  // The moment the dialog opened; until counts from there.
  const [opened] = useState(() => Date.now());
  const until = new Date(opened + hours * 3600_000);
  const m = useMutation({
    mutationFn: async () =>
      unwrap(
        await api.POST("/service-down/mute", {
          body: { key: it.key, until: until.toISOString(), reason: reason.trim() },
        }),
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["service-down"] });
      void qc.invalidateQueries({ queryKey: ["attention"] });
      onClose();
    },
  });
  return (
    <Modal title={tr("c.servicedownbanner.dempen_tot")} onClose={onClose}>
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault();
          if (reason.trim()) m.mutate();
        }}
      >
        <p className="text-sm">
          <span className="font-medium">{it.title}</span>{" "}
          {tr("c.servicedownbanner.dempen_uitleg", { until: until.toLocaleString() })}
        </p>
        <Field label={tr("c.servicedownbanner.hoe_lang")} htmlFor="mute-hours">
          <Select id="mute-hours" value={hours} onChange={(e) => setHours(Number(e.target.value))}>
            {muteChoices.map((c) => (
              <option key={c.hours} value={c.hours}>
                {tr(c.key)}
              </option>
            ))}
          </Select>
        </Field>
        <Field label={tr("common.reden")} htmlFor="mute-reason" hint={tr("c.servicedownbanner.dempen_hint")}>
          <Input id="mute-reason" value={reason} maxLength={200} onChange={(e) => setReason(e.target.value)} required />
        </Field>
        {m.isError && <Alert>{(m.error as Error).message}</Alert>}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button type="submit" disabled={m.isPending || !reason.trim()}>
            {tr("c.servicedownbanner.dempen")}</Button>
        </div>
      </form>
    </Modal>
  );
}
