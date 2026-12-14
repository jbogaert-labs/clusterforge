"use client";

import Link from "next/link";
import { useState } from "react";
import { ago, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Alert, Badge, Card, cx } from "@/components/ui";
import { ifaceType, useHostNetwork, type HostInterface } from "@/lib/map";
import { tr } from "@/lib/tr";

const typeOrder = ["bridge", tr("c.proxmox.hostnetworkcard.ovsbridge"), "bond", tr("c.proxmox.hostnetworkcard.ovsbond"), "vlan", "eth"];

function rank(i: HostInterface) {
  const r = typeOrder.indexOf(i.type);
  return r < 0 ? typeOrder.length : r;
}

// HostNetworkCard toont per host van een koppeling het netwerk zoals
// Proxmox het kent: bridges met hun poorten, bonds, VLAN's en adressen.
export function HostNetworkCard({ connectionId }: { connectionId: string }) {
  const q = useHostNetwork(connectionId);
  const [chosen, setChosen] = useState<string | null>(null);
  const hosts = q.data?.hosts ?? [];
  const cur = hosts.find((h) => h.host === chosen) ?? hosts[0];
  const ifaces = [...(cur?.interfaces ?? [])].sort(
    (a, b) => rank(a) - rank(b) || a.iface.localeCompare(b.iface, "nl", { numeric: true }),
  );

  return (
    <Card
      title={
        <span className="flex items-center justify-between gap-2">
          {tr("common.netwerk")}<Link href="/kaart?laag=netwerk" className="text-sm font-normal text-brand-600 hover:underline dark:text-brand-500">
            {tr("c.proxmox.hostnetworkcard.op_de_kaart")}</Link>
        </span>
      }
    >
      {q.isLoading ? (
        <p className="text-sm text-slate-500">{tr("common.laden")}</p>
      ) : hosts.length === 0 ? (
        <p className="text-sm text-slate-500">
          {tr("c.proxmox.hostnetworkcard.het_netwerk_van_de_hosts")}</p>
      ) : (
        <div className="space-y-3">
          {hosts.length > 1 && (
            <div className="flex gap-1 border-b border-slate-200 dark:border-slate-800" role="tablist">
              {hosts.map((h) => (
                <button
                  key={h.host}
                  type="button"
                  role="tab"
                  aria-selected={cur?.host === h.host}
                  onClick={() => setChosen(h.host)}
                  className={cx(
                    "-mb-px border-b-2 px-3 py-1.5 text-sm font-medium",
                    cur?.host === h.host
                      ? "border-brand-600 text-brand-700 dark:text-sky-300"
                      : "border-transparent text-slate-500 hover:text-slate-700 dark:hover:text-slate-300",
                  )}
                >
                  {h.host}
                  {h.error && <span className="ml-1 text-red-600">!</span>}
                </button>
              ))}
            </div>
          )}
          {cur?.error && (
            <Alert>
              {tr("c.proxmox.hostnetworkcard.het_netwerk_van_lezen_mislukte", { host: cur.host, error: cur.error })}</Alert>
          )}
          {ifaces.length === 0 ? (
            <p className="text-sm text-slate-500">{tr("c.proxmox.hostnetworkcard.geen_interfaces")}</p>
          ) : (
            <div className="overflow-x-auto">
              <table className={tableClass}>
                <thead className="border-b border-slate-200 dark:border-slate-800">
                  <tr>
                    <th className={thClass}>{tr("common.interface")}</th>
                    <th className={thClass}>{tr("common.soort")}</th>
                    <th className={thClass}>{tr("c.proxmox.hostnetworkcard.poorten_of_onderlaag")}</th>
                    <th className={thClass}>{tr("common.adres")}</th>
                    <th className={thClass} />
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {ifaces.map((i) => (
                    <tr key={i.iface}>
                      <td className={tdClass}>
                        <span className="font-mono text-xs">{i.iface}</span>
                        {i.comments && <div className="text-[11px] text-slate-500">{i.comments}</div>}
                      </td>
                      <td className={tdClass}>
                        {ifaceType(i.type)}
                        {i.vlan_id ? ` ${i.vlan_id}` : ""}
                      </td>
                      <td className={cx(tdClass, "font-mono text-xs")}>
                        {i.ports.length ? i.ports.join(", ") : i.vlan_raw_device || "–"}
                      </td>
                      <td className={cx(tdClass, "font-mono text-xs")}>
                        {[i.cidr, i.cidr6].filter(Boolean).join(", ") || "–"}
                        {i.gateway && <div className="text-[11px] text-slate-500">{tr("c.proxmox.hostnetworkcard.gateway", { gateway: i.gateway })}</div>}
                      </td>
                      <td className={cx(tdClass, "text-right whitespace-nowrap")}>
                        {i.vlan_aware && <Badge tone="blue">{tr("c.proxmox.hostnetworkcard.vlan_aware")}</Badge>}{" "}
                        {i.mtu && i.mtu !== 1500 ? <Badge>{tr("c.proxmox.hostnetworkcard.mtu", { mtu: i.mtu })}</Badge> : null} {!i.active && <Badge>{tr("common.niet_actief")}</Badge>}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {cur && <p className="text-xs text-slate-500">{tr("c.proxmox.hostnetworkcard.gelezen", { ago: ago(cur.read_at) })}</p>}
        </div>
      )}
    </Card>
  );
}
