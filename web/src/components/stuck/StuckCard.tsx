"use client";

import { useState } from "react";
import { RestartService } from "@/components/RestartService";
import { Badge, Button, Card } from "@/components/ui";
import type { components } from "@/lib/api/schema";
import { tr, fmtLocale } from "@/lib/tr";

// StuckCard toont wat op een node vastzit in de kernel (testronde 30/11,
// punt 10 en 11): processen in D-state met waarop ze wachten, en
// FUSE-mounts die niet antwoorden. Op een Proxmox-host staat er de knop
// pvestatd herstarten bij (het Herstarten-venster vraagt bevestiging).

type Stuck = components["schemas"]["StuckFacts"];
type Proc = NonNullable<Stuck["processes"]>[number];

function cause(p: Proc): string {
  const w = (p.wchan ?? "").toLowerCase();
  if (w === "request_wait_answer" || w.startsWith("fuse_")) return tr("c.stuck.stuckcard.fuse_mount");
  if (p.comm === "iscsiadm" || w.includes("iscsi")) return "iSCSI";
  if (w.includes("nfs") || w.startsWith("rpc_")) return "NFS";
  if (w.includes("zfs") || w.startsWith("zio_") || w.startsWith("txg_") || w.startsWith("cv_")) return "ZFS";
  if (w.startsWith("io_schedule") || w.startsWith("blk_") || w.includes("jbd2") || w.includes("wait_on_page") || w.includes("folio_wait"))
    return "schijf";
  return "onbekend";
}

const fmt = new Intl.DateTimeFormat(fmtLocale(), { dateStyle: "short", timeStyle: "short" });

export function StuckCard({ nodeId, stuck, pveHost, isAdmin }: { nodeId: string; stuck: Stuck; pveHost: boolean; isAdmin: boolean }) {
  const [unit, setUnit] = useState<string | null>(null);
  const procs = stuck.processes ?? [];
  const mounts = stuck.mounts ?? [];
  if (procs.length === 0 && mounts.length === 0) return null;
  return (
    <Card title={tr("c.stuck.stuckcard.vast_in_de_kernel")}>
      <div className="space-y-3 text-sm">
        <p className="text-slate-500">
          {tr("c.stuck.stuckcard.processen_in_d_state_wachten")}</p>
        {mounts.map((m) => (
          <div key={m.path} className="flex flex-wrap items-center gap-2">
            <Badge tone="red">{tr("c.stuck.stuckcard.mount_antwoordt_niet")}</Badge>
            <span className="font-mono">{m.path}</span>
            <span className="text-xs text-slate-500">
              {tr("c.stuck.stuckcard.sinds", { fstype: m.fstype })}{" "}{fmt.format(new Date(m.since))}
              {m.unit ? tr("c.stuck.dienst", { v: m.unit }) : m.container ? `, container ${m.container}` : ""}
            </span>
            {isAdmin && m.unit && (
              <Button variant="secondary" className="ml-auto px-2 py-1 text-xs" onClick={() => setUnit(m.unit!)}>
                {tr("c.stuck.stuckcard.mount_herstarten")}</Button>
            )}
          </div>
        ))}
        {procs.length > 0 && (
          <div className="relative -mx-4 overflow-x-auto sm:mx-0">
            <table className="min-w-full text-left text-sm">
              <thead className="text-xs text-slate-500">
                <tr>
                  <th className="py-1 pr-3">{tr("c.stuck.stuckcard.proces")}</th>
                  <th className="py-1 pr-3">{tr("c.stuck.stuckcard.wacht_op")}</th>
                  <th className="py-1 pr-3">{tr("common.van_2")}</th>
                  <th className="py-1">{tr("c.stuck.stuckcard.sinds_2")}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {procs.map((p) => (
                  <tr key={p.pid}>
                    <td className="py-1 pr-3">
                      {p.comm} <span className="text-xs text-slate-500">({p.pid})</span>
                    </td>
                    <td className="py-1 pr-3">
                      {cause(p)} {p.wchan && <span className="font-mono text-xs text-slate-500">{p.wchan}</span>}
                    </td>
                    <td className="py-1 pr-3 text-xs">{p.unit || p.container || "–"}</td>
                    <td className="py-1 text-xs whitespace-nowrap">{fmt.format(new Date(p.since))}</td>
                  </tr>
                ))}
              </tbody>
            </table>
            {(stuck.more ?? 0) > 0 && <p className="mt-1 text-xs text-slate-500">{tr("c.stuck.stuckcard.en_nog")}{" "}{stuck.more}.</p>}
          </div>
        )}
        {pveHost && isAdmin && (
          <div className="flex flex-wrap items-center gap-2">
            <Button variant="secondary" onClick={() => setUnit("pvestatd")}>
              {tr("c.stuck.stuckcard.pvestatd_herstarten")}</Button>
            <span className="text-xs text-slate-500">
              {tr("c.stuck.stuckcard.maakt_een_grijze_node_in")}</span>
          </div>
        )}
      </div>
      {unit && <RestartService unit={unit} nodeIds={[nodeId]} onClose={() => setUnit(null)} />}
    </Card>
  );
}
