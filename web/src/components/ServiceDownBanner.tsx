"use client";

import Link from "next/link";
import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { RestartService } from "@/components/RestartService";
import { useIsAdmin } from "@/lib/inventory";
import { useVmAction } from "@/lib/proxmox";
import { useServiceDown, type ServiceDownItem } from "@/lib/servicedown";
import { tr } from "@/lib/tr";

// ServiceDownBanner is de rode balk bovenaan het overzicht (testronde
// 30/11): alleen wat echt plat ligt, zodat het niet tussen de rest
// verdrinkt. Een container met onboot=1 die uit staat, krijgt een knop
// Starten (met bevestiging).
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
    </li>
  );
}
