"use client";

import { useState } from "react";
import { IncidentTable } from "@/components/incidents/Incidents";
import { QueryState } from "@/components/inventory/bits";
import { PageHeader, Select } from "@/components/ui";
import { incidentPeriods, useIncidents } from "@/lib/incidents";
import { tr } from "@/lib/tr";

export default function IncidentsPage() {
  const [period, setPeriod] = useState("30d");
  const [status, setStatus] = useState<"" | "open" | "resolved">("");
  const [tests, setTests] = useState(false);
  const days = incidentPeriods.find((p) => p.value === period)?.days ?? 30;
  const q = useIncidents({
    days,
    status: status || undefined,
    includeTests: tests,
    limit: 200,
  });

  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.incidenten.incidenten")}
        description={tr("p.incidenten.storingen_die_clusterforge_zag_elk")}
      />
      <div className="flex flex-wrap items-center gap-3">
        <Select aria-label={tr("common.periode")} className="w-36" value={period} onChange={(e) => setPeriod(e.target.value)}>
          {incidentPeriods.map((p) => (
            <option key={p.value} value={p.value}>
              {p.label}
            </option>
          ))}
        </Select>
        <Select
          aria-label={tr("common.status")}
          className="w-44"
          value={status}
          onChange={(e) => setStatus(e.target.value as "" | "open" | "resolved")}
        >
          <option value="">{tr("p.incidenten.open_en_opgelost")}</option>
          <option value="open">{tr("p.incidenten.alleen_open")}</option>
          <option value="resolved">{tr("p.incidenten.alleen_opgelost")}</option>
        </Select>
        <label className="inline-flex cursor-pointer items-center gap-2 text-sm">
          <input
            type="checkbox"
            className="size-4 rounded border-slate-300"
            checked={tests}
            onChange={(e) => setTests(e.target.checked)}
          />
          {tr("p.incidenten.ook_incidenten_door_een_failovertest")}</label>
      </div>
      <QueryState q={q}>
        {q.data && (
          <>
            <IncidentTable
              items={q.data.items}
              empty={status === "open" ? tr("p.incidenten.geen_open_incidenten_alles_draait") : tr("p.incidenten.geen_incidenten_in_deze_periode")}
            />
            {q.data.has_more && <p className="text-sm text-slate-500">{tr("p.incidenten.er_zijn_meer_incidenten_kies")}</p>}
          </>
        )}
      </QueryState>
    </div>
  );
}
