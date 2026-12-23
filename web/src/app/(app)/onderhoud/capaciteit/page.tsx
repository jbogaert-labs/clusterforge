"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import Link from "next/link";
import { useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { Empty, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Alert, Badge, Button, Card, Input, PageHeader } from "@/components/ui";
import { useMe } from "@/lib/auth";
import { call } from "@/lib/replace";
import { tr, fmtDec, fmtLocale } from "@/lib/tr";

// Capaciteitsplanning (backlog 4): per schijf de groei en wanneer hij vol
// zit, met een drempel in weken voor het overzicht. Backlog 23: ook het
// geheugen van de Proxmox-hosts (piek per dag, vol bij 90 %). Backlog 34:
// ook de CPU (piek per dag in honderdsten van een procent, met de vCPU's
// van de gasten tegenover de cores).

type Point = { day: string; used_bytes: number; size_bytes: number };
type Item = {
  kind: "node" | "storage" | "memory" | "cpu" | "pbs";
  key: string;
  label: string;
  location: string;
  href: string;
  used_bytes: number;
  size_bytes: number;
  percent: number;
  per_week_bytes: number | null;
  days_left: number | null;
  soon: boolean;
  points: Point[];
  vcpus?: number;
  cores?: number;
};
type Mode = "disk" | "memory" | "cpu";
type Capacity = { weeks: number; window_days: number; items: Item[] };

const linkClass = "text-brand-600 hover:underline dark:text-sky-300";

function size(b: number) {
  const a = Math.abs(b);
  if (a >= 1 << 40) return `${(b / (1 << 40)).toFixed(1)} TiB`;
  if (a >= 1 << 30) return `${(b / (1 << 30)).toFixed(1)} GiB`;
  return `${Math.round(b / (1 << 20))} MiB`;
}

function daysText(d: number) {
  if (d < 1) return tr("p.onderhoud.capaciteit.binnen_een_dag");
  if (d < 14) return Math.round(d) === 1 ? tr("p.onderhoud.capaciteit.over_1_dag") : tr("p.onderhoud.capaciteit.over_dagen", { Math: Math.round(d) });
  if (d > 365 * 2) return tr("p.onderhoud.capaciteit.over_meer_dan_twee_jaar");
  return tr("p.onderhoud.capaciteit.over_weken", { Math: Math.round(d / 7) });
}

// Spark tekent de bezetting in procent over de metingen.
function Spark({ points }: { points: Point[] }) {
  if (points.length < 2) return null;
  const w = 96;
  const h = 24;
  const ys = points.map((p) => (p.size_bytes > 0 ? p.used_bytes / p.size_bytes : 0));
  const min = Math.min(...ys);
  const max = Math.max(...ys);
  const span = max - min || 1;
  const d = ys.map((y, i) => `${i === 0 ? "M" : "L"}${((i / (ys.length - 1)) * w).toFixed(1)},${(h - 2 - ((y - min) / span) * (h - 4)).toFixed(1)}`).join(" ");
  return (
    <svg width={w} height={h} viewBox={`0 0 ${w} ${h}`} aria-hidden className="text-brand-600 dark:text-sky-300">
      <path d={d} fill="none" stroke="currentColor" strokeWidth={1.5} />
    </svg>
  );
}

// cpuGrowth: de groei van de CPU-piek in procentpunten per week.
function cpuGrowth(perWeek: number) {
  const p = perWeek / 100;
  return tr("common.f.procentpunt", { v: (p >= 0 ? "+" : "") + p.toLocaleString(fmtLocale(), { minimumFractionDigits: 1, maximumFractionDigits: 1 }) });
}

function kindLabel(kind: Item["kind"]) {
  return kind === "node" ? tr("common.woord.bestandssysteem") : kind === "memory" ? tr("common.woord.geheugen") : kind === "cpu" ? tr("common.woord.processor") : kind === "pbs" ? tr("p.onderhoud.capaciteit.pbs_datastore") : tr("p.onderhoud.capaciteit.proxmox_opslag");
}

function ItemsTable({ items, mode }: { items: Item[]; mode: Mode }) {
  return (
    <div className="overflow-x-auto">
      <table className={tableClass}>
        <thead className="border-b border-slate-200 dark:border-slate-800">
          <tr>
            <th className={thClass}>{mode === "disk" ? tr("p.onderhoud.capaciteit.schijf") : tr("common.host")}</th>
            <th className={thClass}>{tr("common.waar")}</th>
            <th className={thClass}>{tr("p.onderhoud.capaciteit.bezet")}</th>
            <th className={thClass}>{tr("p.onderhoud.capaciteit.groei_per_week")}</th>
            <th className={thClass}>{tr("p.onderhoud.capaciteit.vol")}</th>
            <th className={thClass}>{tr("p.onderhoud.capaciteit.trend")}</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
          {items.map((it) => (
            <tr key={`${it.kind}:${it.key}`}>
              <td className={tdClass}>
                <Link href={it.href} className={linkClass}>
                  {it.label}
                </Link>
                <span className="block text-xs text-slate-500">{kindLabel(it.kind)}</span>
              </td>
              <td className={tdClass}>{it.location}</td>
              <td className={tdClass}>
                <Badge tone={it.percent >= 90 ? "red" : it.percent >= 80 ? "amber" : "slate"}>{Math.round(it.percent)} %</Badge>
                {mode === "cpu" ? (
                  it.vcpus !== undefined &&
                  it.cores !== undefined && (
                    <span className="block text-xs text-slate-500">
                      {tr("p.onderhoud.capaciteit.vcpu_op_cores", { vcpus: it.vcpus, cores: it.cores })}{it.cores > 0 && it.vcpus > it.cores && ` (${fmtDec((it.vcpus / it.cores), 1)}×)`}
                    </span>
                  )
                ) : (
                  <span className="block text-xs text-slate-500">
                    {tr("p.onderhoud.capaciteit.van", { size: size(it.used_bytes), size2: size(it.size_bytes) })}</span>
                )}
              </td>
              <td className={tdClass}>{it.per_week_bytes === null ? <span className="text-slate-500 dark:text-slate-400">{tr("p.onderhoud.capaciteit.nog_te_weinig_metingen")}</span> : mode === "cpu" ? cpuGrowth(it.per_week_bytes) : size(it.per_week_bytes)}</td>
              <td className={tdClass}>
                {it.days_left === null ? (
                  <span className="text-slate-500 dark:text-slate-400">{it.per_week_bytes === null ? "–" : tr("p.onderhoud.capaciteit.groeit_niet")}</span>
                ) : (
                  <Badge tone={it.days_left <= 7 ? "red" : it.soon ? "amber" : "slate"}>{daysText(it.days_left)}</Badge>
                )}
              </td>
              <td className={tdClass}>
                <Spark points={it.points} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

export default function CapacityPage() {
  const admin = useMe().data?.user.role === "admin";
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ["capacity"], queryFn: () => call<Capacity>("GET", "/capacity") });
  const [weeks, setWeeks] = useState<string | null>(null);
  const save = useMutation({
    mutationFn: (w: number) => call<Capacity>("PUT", "/capacity/settings", { weeks: w }),
    onSuccess: (d) => {
      qc.setQueryData(["capacity"], d);
      setWeeks(null);
      void qc.invalidateQueries({ queryKey: ["attention"] });
    },
  });
  const data = q.data;
  const shown = weeks ?? String(data?.weeks ?? "");
  const disks = data?.items.filter((i) => i.kind === "node" || i.kind === "storage" || i.kind === "pbs") ?? [];
  const mem = data?.items.filter((i) => i.kind === "memory") ?? [];
  const cpu = data?.items.filter((i) => i.kind === "cpu") ?? [];
  const soon = disks.filter((i) => i.soon);

  const submit = async () => {
    const w = Number(shown);
    if (await askConfirm(tr("p.onderhoud.capaciteit.waarschuwen_als_een_schijf_binnen", { w, v: w === 1 ? tr("common.woord.week") : tr("common.woord.weken") }), { confirmLabel: tr("common.bewaren_2") })) save.mutate(w);
  };

  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.onderhoud.capaciteit.capaciteit")}
        description={tr("p.onderhoud.capaciteit.per_schijf_hoe_snel_hij")}
      />
      <QueryState q={q}>
        {data && (
          <>
            <Card title={tr("p.onderhoud.capaciteit.drempel")}>
              <div className="flex flex-wrap items-end gap-3 text-sm">
                <label className="block">
                  <span className="text-xs text-slate-500">{tr("p.onderhoud.capaciteit.waarschuwen_als_een_schijf_vol")}</span>
                  <Input
                    type="number"
                    min={1}
                    max={52}
                    className="w-28"
                    value={shown}
                    disabled={!admin}
                    onChange={(e) => setWeeks(e.target.value)}
                  />
                </label>
                {admin && (
                  <Button
                    variant="secondary"
                    disabled={save.isPending || weeks === null || Number(shown) === data.weeks || !(Number(shown) >= 1 && Number(shown) <= 52)}
                    onClick={() => void submit()}
                  >
                    {tr("p.onderhoud.capaciteit.bewaren")}</Button>
                )}
                <span className="text-xs text-slate-500">
                  {tr("p.onderhoud.capaciteit.binnen_een_week_is_rood", { window_days: data.window_days })}</span>
              </div>
              {save.error && <Alert>{save.error instanceof Error ? save.error.message : tr("common.bewaren_mislukte")}</Alert>}
            </Card>
            {soon.length > 0 && (
              <Alert>
                {soon.length === 1 ? tr("p.onderhoud.capaciteit.een_schijf_zit") : tr("p.onderhoud.capaciteit.n_schijven_zitten", { count: soon.length })} {" "}{tr("p.onderhoud.capaciteit.binnen", { weeks: data.weeks })}{" "}{data.weeks === 1 ? tr("p.onderhoud.capaciteit.week") : tr("p.onderhoud.capaciteit.weken")} {" "}{tr("p.onderhoud.capaciteit.vol_maak_ruimte_vrij_bij")}{" "}
                <Link href="/onderhoud/resources" className="underline">
                  {tr("p.onderhoud.capaciteit.resources")}</Link>{" "}
                {tr("p.onderhoud.capaciteit.of_vergroot_de_schijf")}</Alert>
            )}
            {data.items.length === 0 ? (
              <Empty>{tr("p.onderhoud.capaciteit.nog_geen_metingen_de_eerste")}</Empty>
            ) : (
              <>
                {disks.length > 0 && (
                  <Card title={tr("p.onderhoud.capaciteit.schijven")}>
                    <ItemsTable items={disks} mode="disk" />
                  </Card>
                )}
                {mem.length > 0 && (
                  <Card title={tr("p.onderhoud.capaciteit.geheugen_van_de_proxmox_hosts")}>
                    <p className="mb-2 text-xs text-slate-500">
                      {tr("p.onderhoud.capaciteit.de_hoogste_bezetting_van_elke")}</p>
                    <ItemsTable items={mem} mode="memory" />
                  </Card>
                )}
                {cpu.length > 0 && (
                  <div id="cpu">
                    <Card title={tr("p.onderhoud.capaciteit.cpu_van_de_proxmox_hosts")}>
                      <p className="mb-2 text-xs text-slate-500">
                        {tr("p.onderhoud.capaciteit.de_hoogste_belasting_van_elke")}</p>
                      <ItemsTable items={cpu} mode="cpu" />
                    </Card>
                  </div>
                )}
              </>
            )}
          </>
        )}
      </QueryState>
    </div>
  );
}
