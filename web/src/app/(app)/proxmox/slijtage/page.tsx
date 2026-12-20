"use client";

import { useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { Empty, formatBytes, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Meter } from "@/components/pve/bits";
import { Badge, Card, PageHeader } from "@/components/ui";
import { call } from "@/lib/replace";
import { tr, fmtLocale } from "@/lib/tr";

// Testronde 30/11, punt 15: SSD-slijtage per node. ClusterForge leest de
// schijven van de Proxmox-hosts (en via smartctl van de gewone nodes) om de zes uur en bewaart per dag één meting;
// de trend zegt hoe snel een SSD slijt en wanneer hij op is. Vanaf 70% komt
// er een melding (en opnieuw bij 80 en 90), bij een SMART-fout meteen.
// Volgt internal/httpapi/diskwear.go.

type WearDisk = {
  node_id: string;
  hostname: string;
  devpath: string;
  model?: string;
  serial?: string;
  type?: string;
  size: number;
  health?: string;
  healthy: boolean;
  used?: number;
  read_at: string;
  history: { day: string; used: number }[];
  per_month?: number;
  days_left?: number;
};

const dateFmt = new Intl.DateTimeFormat(fmtLocale(), { day: "numeric", month: "short", year: "numeric" });
const timeFmt = new Intl.DateTimeFormat(fmtLocale(), { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" });

function left(days?: number) {
  if (days === undefined) return null;
  if (days > 3650) return tr("p.proxmox.slijtage.meer_dan_10_jaar");
  if (days > 730) return tr("p.proxmox.slijtage.ongeveer_jaar", { count: Math.round(days / 365) });
  if (days > 60) return tr("p.proxmox.slijtage.ongeveer_maanden", { count: Math.round(days / 30) });
  return tr("p.proxmox.slijtage.dagen", { days });
}

// Spark tekent de dagmetingen als een klein lijntje (0–100%).
function Spark({ points }: { points: { day: string; used: number }[] }) {
  if (points.length < 2) return null;
  const w = 96;
  const h = 24;
  const step = w / (points.length - 1);
  const d = points.map((p, i) => `${i ? "L" : "M"}${(i * step).toFixed(1)},${(h - (p.used / 100) * h).toFixed(1)}`).join(" ");
  return (
    <svg width={w} height={h} viewBox={`0 0 ${w} ${h}`} aria-label={tr("p.proxmox.slijtage.van_naar", { used: points[0].used, used2: points[points.length - 1].used })} className="text-slate-500">
      <path d={d} fill="none" stroke="currentColor" strokeWidth="1.5" />
    </svg>
  );
}

export default function DiskWearPage() {
  const q = useQuery({
    queryKey: ["disk-wear"],
    queryFn: () => call<{ items: WearDisk[]; warn: number; every_hours: number }>("GET", "/disk-wear"),
    refetchInterval: 300_000,
  });
  const items = q.data?.items ?? [];
  const warn = q.data?.warn ?? 70;
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.proxmox.slijtage.slijtage_van_schijven")}
        description={tr("p.proxmox.slijtage.hoeveel_van_de_levensduur_van", { warn })}
      />
      <Card>
        <QueryState q={q}>
          {items.length === 0 ? (
            <Empty>{tr("p.proxmox.slijtage.nog_geen_schijven_gelezen_clusterforge", { every_hours: q.data?.every_hours ?? 6 })}</Empty>
          ) : (
            <div className="relative -mx-4 overflow-x-auto sm:mx-0">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>{tr("common.host")}</th>
                    <th className={thClass}>{tr("common.schijf_2")}</th>
                    <th className={thClass}>SMART</th>
                    <th className={thClass}>{tr("p.proxmox.slijtage.verbruikt")}</th>
                    <th className={thClass}>{tr("p.proxmox.slijtage.trend")}</th>
                    <th className={thClass}>{tr("p.proxmox.slijtage.op_over")}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {items.map((d) => (
                    <tr key={`${d.node_id}/${d.serial || d.devpath}`}>
                      <td className={tdClass}>
                        <Link href={`/nodes/detail?id=${d.node_id}`} className="hover:underline">
                          {d.hostname}
                        </Link>
                      </td>
                      <td className={tdClass}>
                        {d.devpath} {d.model}
                        <span className="block text-xs text-slate-500">
                          {[d.type, d.size ? formatBytes(d.size) : "", d.serial].filter(Boolean).join(" · ")}
                        </span>
                      </td>
                      <td className={tdClass}>{d.healthy ? <span className="text-slate-500">{d.health || "–"}</span> : <Badge tone="red">{d.health}</Badge>}</td>
                      <td className={tdClass + " min-w-32"}>
                        {d.used === undefined ? (
                          <span className="text-slate-500 dark:text-slate-400" title={tr("p.proxmox.slijtage.een_hdd_of_een_schijf")}>
                            –
                          </span>
                        ) : (
                          <span className="flex items-center gap-2">
                            <Meter value={d.used} warn={warn} crit={90} label={tr("p.proxmox.slijtage.verbruikt_f", { name: d.devpath })} />
                            <span className="text-sm tabular-nums">{d.used}%</span>
                          </span>
                        )}
                      </td>
                      <td className={tdClass}>
                        <span className="flex items-center gap-2">
                          <Spark points={d.history} />
                          {d.per_month !== undefined && <span className="text-xs whitespace-nowrap text-slate-500">{tr("p.proxmox.slijtage.maand", { per_month: d.per_month.toFixed(1) })}</span>}
                        </span>
                        {d.history.length > 0 && <span className="block text-xs text-slate-500 dark:text-slate-400">{tr("p.proxmox.slijtage.sinds")}{" "}{dateFmt.format(new Date(d.history[0].day))}</span>}
                      </td>
                      <td className={tdClass + " text-sm"}>{left(d.days_left) ?? <span className="text-slate-500 dark:text-slate-400">–</span>}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {items.length > 0 && (
            <p className="mt-3 text-xs text-slate-500">
              {tr("p.proxmox.slijtage.laatst_gelezen")}{" "}{timeFmt.format(new Date(items.map((d) => d.read_at).sort().at(-1)!))}{tr("p.proxmox.slijtage.de_trend_telt_vanaf_twee")}</p>
          )}
        </QueryState>
      </Card>
    </div>
  );
}
