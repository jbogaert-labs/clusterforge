"use client";

import Link from "next/link";
import { useState } from "react";
import { QueryState } from "@/components/inventory/bits";
import {
  Map3DCanvas,
  nodeColor,
  severityColors,
  type Placed,
} from "@/components/monitor/Map3DCanvas";
import { Alert, Badge, Button, Card, Input, PageHeader } from "@/components/ui";
import { severityLabel, severityTone, useMonMap3D } from "@/lib/monitor";
import { tr } from "@/lib/tr";

// Monitoring: the 3D network map. One plane per network (VLAN or subnet),
// with the hosts, discovered devices, clusters, proxies and firewalls, in
// the colour of their worst open problem.

export default function MonitorMap3DPage() {
  const q = useMonMap3D();
  const [devices, setDevices] = useState(true);
  const [problems, setProblems] = useState(false);
  const [rotate, setRotate] = useState(false);
  const [search, setSearch] = useState("");
  const [sel, setSel] = useState<Placed | null>(null);
  const data = q.data;
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.monitor.m3_title")}
        description={tr("p.monitor.m3_desc")}
      />
      <Card>
        <div className="mb-3 flex flex-wrap items-center gap-4 text-sm">
          <Input
            className="max-w-xs"
            value={search}
            placeholder={tr("p.monitor.m3_search")}
            aria-label={tr("p.monitor.m3_search")}
            onChange={(e) => setSearch(e.target.value)}
          />
          <label className="flex items-center gap-2">
            <input
              type="checkbox"
              checked={devices}
              onChange={(e) => setDevices(e.target.checked)}
            />
            {tr("p.monitor.m3_devices")}
          </label>
          <label className="flex items-center gap-2">
            <input
              type="checkbox"
              checked={problems}
              onChange={(e) => setProblems(e.target.checked)}
            />
            {tr("p.monitor.m3_problems")}
          </label>
          <label className="flex items-center gap-2">
            <input
              type="checkbox"
              checked={rotate}
              onChange={(e) => setRotate(e.target.checked)}
            />
            {tr("p.monitor.m3_rotate")}
          </label>
        </div>
        <QueryState q={q}>
          {data &&
            (data.nodes.length === 0 ? (
              <Alert kind="info">{tr("p.monitor.m3_empty")}</Alert>
            ) : (
              <div className="grid gap-4 lg:grid-cols-[1fr_18rem]">
                <Map3DCanvas
                  data={data}
                  showDevices={devices}
                  onlyProblems={problems}
                  search={search}
                  rotate={rotate}
                  noLayerLabel={tr("p.monitor.m3_no_network")}
                  selected={sel?.id ?? null}
                  onSelect={setSel}
                />
                <div className="space-y-4 text-sm">
                  {sel ? (
                    <Details n={sel} onClose={() => setSel(null)} />
                  ) : (
                    <p className="text-slate-500">{tr("p.monitor.m3_hint")}</p>
                  )}
                  <Legend />
                  <p className="text-slate-500">
                    {tr("p.monitor.m3_counts", {
                      layers: data.layers.length,
                      hosts: data.nodes.filter((n) => n.kind === "host").length,
                      devices: data.nodes.filter((n) => n.kind === "device")
                        .length,
                    })}
                  </p>
                  {data.truncated && (
                    <Alert kind="info">{tr("p.monitor.m3_truncated")}</Alert>
                  )}
                </div>
              </div>
            ))}
        </QueryState>
      </Card>
    </div>
  );
}

function Details({ n, onClose }: { n: Placed; onClose: () => void }) {
  return (
    <div className="space-y-2 rounded-md border border-slate-200 p-3 dark:border-slate-700">
      <div className="flex items-start gap-2">
        <span
          className="mt-1 inline-block h-3 w-3 shrink-0 rounded-full"
          style={{ background: nodeColor(n) }}
        />
        <div className="min-w-0 flex-1">
          <div className="font-medium break-words">{n.label}</div>
          <div className="text-xs text-slate-500">
            {tr(`p.monitor.m3_kind_${n.kind}`)}
            {n.address && ` · ${n.address}`}
          </div>
        </div>
        <Button
          variant="ghost"
          onClick={onClose}
          aria-label={tr("common.sluiten")}
        >
          ×
        </Button>
      </div>
      {n.detail && (
        <div className="text-slate-600 dark:text-slate-300">{n.detail}</div>
      )}
      {n.problems > 0 && (
        <Badge tone={severityTone(n.severity)}>
          {tr("p.monitor.m3_open", {
            n: n.problems,
            sev: severityLabel(n.severity),
          })}
        </Badge>
      )}
      {!n.enabled && <Badge>{tr("p.monitor.m3_disabled")}</Badge>}
      {n.kind === "host" && n.ref && (
        <div className="flex flex-wrap gap-3 pt-1">
          <Link
            className="text-brand-600 hover:underline"
            href={`/monitor/latest?host=${n.ref}`}
          >
            {tr("p.monitor.m3_latest")}
          </Link>
          <Link
            className="text-brand-600 hover:underline"
            href="/monitor/problems"
          >
            {tr("p.monitor.m3_to_problems")}
          </Link>
        </div>
      )}
      {n.kind === "device" && (
        <Link className="text-brand-600 hover:underline" href="/monitor/hosts">
          {tr("p.monitor.m3_add_host")}
        </Link>
      )}
    </div>
  );
}

function Legend() {
  const dot = (c: string, label: string) => (
    <li key={label} className="flex items-center gap-2">
      <span
        className="inline-block h-2.5 w-2.5 rounded-full"
        style={{ background: c }}
      />
      {label}
    </li>
  );
  return (
    <ul className="space-y-1 text-xs text-slate-600 dark:text-slate-300">
      {dot("#22c55e", tr("p.monitor.m3_kind_host"))}
      {dot("#94a3b8", tr("p.monitor.m3_kind_device"))}
      {dot("#a78bfa", tr("p.monitor.m3_kind_cluster"))}
      {dot("#38bdf8", tr("p.monitor.m3_kind_proxy"))}
      {dot("#f97316", tr("p.monitor.m3_kind_firewall"))}
      {[2, 3, 4, 5].map((s) => dot(severityColors[s], severityLabel(s)))}
    </ul>
  );
}
