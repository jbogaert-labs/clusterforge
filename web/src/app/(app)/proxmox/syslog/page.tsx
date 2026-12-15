"use client";

import Link from "next/link";
import { Suspense, useState } from "react";
import { QueryState } from "@/components/inventory/bits";
import { DatacenterGate } from "@/components/pve/bits";
import { Button, Card, cx, Field, Input, PageHeader, Select } from "@/components/ui";
import { usePveGet, type Datacenter } from "@/lib/pve";
import { tr } from "@/lib/tr";

// Het systeemlogboek van een Proxmox-host (fase 26 M6), zoals in de
// Proxmox-GUI onder host → System → Syslog. Voor zoeken over meerdere
// nodes en diensten is er de pagina Logs (fase 23).

export default function SyslogPage() {
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.proxmox.syslog.syslog")}
        description={
          <>
            {tr("p.proxmox.syslog.het_journal_van_een_proxmox")}{" "}
            <Link href="/logs" className="underline">
              {tr("common.logs")}</Link>
            .
          </>
        }
      />
      <Suspense>
        <DatacenterGate>{(dc) => <SyslogView key={dc.id} dc={dc} />}</DatacenterGate>
      </Suspense>
    </div>
  );
}

const levels: [string, RegExp][] = [
  ["fouten", /\b(error|err|fail(ed|ure)?|fatal|crit(ical)?|panic|segfault|oom|i\/o error)\b/i],
  ["waarschuwingen", /\b(warn(ing)?|timeout|timed out|retry|degraded|unreachable)\b/i],
];

function SyslogView({ dc }: { dc: Datacenter }) {
  const nodes = dc.hosts.map((h) => h.pve_node);
  const [node, setNode] = useState(nodes[0] ?? "");
  const [count, setCount] = useState("500");
  const [filter, setFilter] = useState("");
  const [only, setOnly] = useState("");
  const [live, setLive] = useState(true);
  const q = usePveGet<string[]>(dc.id, `/nodes/${node}/journal`, { params: { lastentries: count }, refetch: live ? 10_000 : false, enabled: !!node });
  const re = levels.find(([k]) => k === only)?.[1];
  const lines = (q.data ?? []).filter((l) => (!filter || l.toLowerCase().includes(filter.toLowerCase())) && (!re || re.test(l)) && !/^-- (No entries|cursor:)/.test(l));

  return (
    <Card>
      <div className="mb-3 grid gap-3 sm:grid-cols-[12rem_8rem_10rem_1fr_auto] sm:items-end">
        <Field label={tr("common.host")} htmlFor="sl-n">
          <Select id="sl-n" value={node} onChange={(e) => setNode(e.target.value)}>
            {nodes.map((n) => (
              <option key={n}>{n}</option>
            ))}
          </Select>
        </Field>
        <Field label={tr("common.regels")} htmlFor="sl-c">
          <Select id="sl-c" value={count} onChange={(e) => setCount(e.target.value)}>
            <option>200</option>
            <option>500</option>
            <option>2000</option>
            <option>5000</option>
          </Select>
        </Field>
        <Field label={tr("p.proxmox.syslog.alleen")} htmlFor="sl-o">
          <Select id="sl-o" value={only} onChange={(e) => setOnly(e.target.value)}>
            <option value="">{tr("common.alles_2")}</option>
            {levels.map(([k]) => (
              <option key={k}>{k}</option>
            ))}
          </Select>
        </Field>
        <Field label={tr("common.zoeken")} htmlFor="sl-f">
          <Input id="sl-f" value={filter} onChange={(e) => setFilter(e.target.value)} placeholder={tr("p.proxmox.syslog.corosync_pveproxy_zfs")} />
        </Field>
        <Button variant="secondary" onClick={() => setLive(!live)}>
          {live ? tr("common.pauzeren") : tr("common.volgen")}
        </Button>
      </div>
      <QueryState q={q}>
        <pre className="max-h-[70vh] overflow-auto rounded bg-slate-950 p-3 text-xs leading-5 text-slate-200">
          {lines.length === 0 ? (
            <span className="text-slate-500">{tr("p.proxmox.syslog.geen_regels")}{filter || only ? tr("p.proxmox.syslog.die_passen") : ""}.</span>
          ) : (
            lines.map((l, i) => (
              <div key={i} className={cx(levels[0][1].test(l) ? "text-red-300" : levels[1][1].test(l) ? "text-amber-200" : "")}>
                {l}
              </div>
            ))
          )}
        </pre>
        <p className="mt-2 text-xs text-slate-500">
          {tr("p.proxmox.syslog.van_regels", { count: lines.length, count2: (q.data ?? []).length })}{live ? tr("p.proxmox.syslog.vernieuwt_elke_10_seconden") : tr("p.proxmox.syslog.gepauzeerd")}.
        </p>
      </QueryState>
    </Card>
  );
}
