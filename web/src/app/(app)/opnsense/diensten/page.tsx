"use client";

import { Suspense, useState } from "react";
import { tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { OpnGate } from "@/components/opnsense/bits";
import type { Pending } from "@/components/opnsense/edit";
import { ItemTiles, type ItemSpec } from "@/components/opnsense/ItemTable";
import { Tile as Win } from "@/components/Tiles";
import { Badge, Card, Input, PageHeader } from "@/components/ui";
import { useOpnGet, type OpnFirewall, type OpnSearch } from "@/lib/opnsense";
import { tr } from "@/lib/tr";

export default function OpnServicesPage() {
  return (
    <div className="space-y-6">
      <PageHeader title={tr("p.opnsense.diensten.diensten_en_plugins")} description={tr("p.opnsense.diensten.de_diensten_op_de_opnsense")} />
      <Suspense>
        <OpnGate>
          {(c) => (
            <ItemTiles
              key={c.key}
              c={c}
              specs={logSpecs}
              extra={(n, admin, onChange) => (
                <>
                  <Win>
                    <Services n={n} admin={admin} onChange={onChange} />
                  </Win>
                  <Win wide>
                    <Plugins n={n} admin={admin} onChange={onChange} />
                  </Win>
                </>
              )}
            />
          )}
        </OpnGate>
      </Suspense>
    </div>
  );
}

type Service = { id: string; name: string; description: string; running: number; locked?: number };

const say = (text: string) => <p className="mt-2 text-slate-600 dark:text-slate-300">{text}</p>;

function Services({ n, admin, onChange }: { n: OpnFirewall; admin: boolean; onChange: (p: Pending) => void }) {
  const q = useOpnGet<OpnSearch<Service>>(n.node_id, "core/service/search");
  const rows = q.data?.rows ?? [];
  const act = (s: Service, cmd: "start" | "stop" | "restart") => {
    const path = `core/service/${cmd}/${s.name}${s.id && s.id !== s.name ? `/${s.id}` : ""}`;
    const word = { start: "starten", stop: "stoppen", restart: "herstarten" }[cmd];
    onChange({ calls: [{ path }], before: say(`${s.description || s.name} ${word}.`) });
  };
  return (
    <Card title={tr("common.f.diensten") + `${q.data ? tr("p.opnsense.diensten.gestopt", { length: rows.filter((s) => !s.running).length }) : ""}`}>
      {q.isError ? (
        <p className="text-sm text-red-700 dark:text-red-400">{(q.error as Error).message}</p>
      ) : (
        <ul className="divide-y divide-slate-100 text-sm dark:divide-slate-800">
          {rows.map((s) => (
            <li key={`${s.name}-${s.id}`} className="flex flex-wrap items-center justify-between gap-2 py-1.5">
              <span>
                {s.description || s.name}
                <span className="ml-2 text-xs text-slate-500">{s.name}</span>
              </span>
              <span className="flex items-center gap-2 text-xs">
                <Badge tone={s.running ? "green" : "red"}>{s.running ? tr("common.actief_2") : tr("common.gestopt_2")}</Badge>
                {admin && !s.locked && (
                  <>
                    {s.running ? (
                      <>
                        <button type="button" className="text-slate-500 underline" onClick={() => act(s, "restart")}>
                          {tr("p.opnsense.diensten.herstarten")}
                        </button>
                        <button type="button" className="text-red-700 underline dark:text-red-400" onClick={() => act(s, "stop")}>
                          {tr("p.opnsense.diensten.stoppen")}
                        </button>
                      </>
                    ) : (
                      <button type="button" className="text-slate-500 underline" onClick={() => act(s, "start")}>
                        {tr("p.opnsense.diensten.starten")}
                      </button>
                    )}
                  </>
                )}
              </span>
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}

type Plugin = { name: string; version: string; comment?: string; installed: string; locked?: string; provided?: string; tier?: string };

function Plugins({ n, admin, onChange }: { n: OpnFirewall; admin: boolean; onChange: (p: Pending) => void }) {
  const q = useOpnGet<{ plugin?: Plugin[] }>(n.node_id, "core/firmware/info", { refetch: 120_000 });
  const [filter, setFilter] = useState("");
  const [all, setAll] = useState(false);
  const list = (q.data?.plugin ?? [])
    .filter((p) => all || p.installed === "1")
    .filter((p) => !filter || `${p.name} ${p.comment}`.toLowerCase().includes(filter.toLowerCase()))
    .sort((a, b) => Number(b.installed) - Number(a.installed) || a.name.localeCompare(b.name));
  const installed = (q.data?.plugin ?? []).filter((p) => p.installed === "1").length;
  return (
    <Card title={`Plugins${q.data ? tr("p.opnsense.diensten.n_geinstalleerd", { count: installed }) : ""}`}>
      {q.isError ? (
        <p className="text-sm text-red-700 dark:text-red-400">{(q.error as Error).message}</p>
      ) : (
        <>
          <div className="mb-3 flex flex-wrap items-center gap-3 text-sm">
            <Input placeholder={tr("common.zoeken")} value={filter} onChange={(e) => setFilter(e.target.value)} className="max-w-xs" />
            <label className="flex items-center gap-2">
              <input type="checkbox" checked={all} onChange={(e) => setAll(e.target.checked)} />
              {tr("p.opnsense.diensten.ook_niet_geinstalleerd")}
            </label>
          </div>
          <div className="overflow-x-auto">
            <table className={tableClass}>
              <thead>
                <tr>
                  <th className={thClass}>{tr("p.opnsense.diensten.plugin")}</th>
                  <th className={thClass}>{tr("common.versie")}</th>
                  <th className={thClass}>{tr("common.omschrijving")}</th>
                  {admin && <th className={thClass} />}
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {list.map((p) => (
                  <tr key={p.name}>
                    <td className={`${tdClass} font-medium`}>
                      {p.name}
                      {p.installed === "1" && (
                        <span className="ml-2">
                          <Badge tone="green">{tr("common.geinstalleerd")}</Badge>
                        </span>
                      )}
                    </td>
                    <td className={tdClass}>{p.version}</td>
                    <td className={tdClass}>{p.comment}</td>
                    {admin && (
                      <td className={`${tdClass} text-xs whitespace-nowrap`}>
                        {p.installed === "1" ? (
                          <button
                            type="button"
                            className="text-red-700 underline dark:text-red-400"
                            onClick={() =>
                              onChange({
                                calls: [{ path: `core/firmware/remove/${p.name}` }],
                                before: say(tr("p.opnsense.diensten.plugin_verwijderen", { name: p.name })),
                              })
                            }
                          >
                            {tr("common.verwijderen_2")}
                          </button>
                        ) : (
                          <button
                            type="button"
                            className="text-slate-500 underline"
                            onClick={() =>
                              onChange({
                                calls: [{ path: `core/firmware/install/${p.name}` }],
                                before: say(tr("p.opnsense.diensten.plugin_installeren", { name: p.name })),
                              })
                            }
                          >
                            {tr("p.opnsense.diensten.installeren")}
                          </button>
                        )}
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </>
      )}
    </Card>
  );
}

const logSpecs: ItemSpec[] = [
  {
    title: tr("p.opnsense.diensten.syslog_naar_een_andere_server"),
    search: "syslog/settings/searchDestinations",
    base: "syslog/settings",
    x: tr("p.opnsense.diensten.destination"),
    root: "destination",
    what: tr("p.opnsense.diensten.syslog_bestemming"),
    name: "hostname",
    cols: [
      ["transport", tr("p.opnsense.diensten.transport")],
      ["hostname", tr("common.server")],
      ["port", tr("common.poort")],
      ["description", tr("common.omschrijving")],
    ],
    fields: () => [
      { key: "enabled", label: tr("common.aan"), kind: "check" },
      {
        key: "transport",
        label: tr("p.opnsense.diensten.transport"),
        kind: "select",
        options: [
          ["udp4", tr("p.opnsense.diensten.udp_ipv4")],
          ["tcp4", tr("p.opnsense.diensten.tcp_ipv4")],
          ["tls4", tr("p.opnsense.diensten.tls_ipv4")],
          ["udp6", tr("p.opnsense.diensten.udp_ipv6")],
          ["tcp6", tr("p.opnsense.diensten.tcp_ipv6")],
        ],
      },
      { key: "hostname", label: tr("common.server") },
      { key: "port", label: tr("common.poort") },
      { key: "level", label: tr("p.opnsense.diensten.niveaus"), hint: tr("p.opnsense.diensten.met_komma_s_zoals_info") },
      { key: "description", label: tr("common.omschrijving"), wide: true },
    ],
    defaults: { enabled: "1", transport: "udp4", port: "514" },
  },
  {
    title: tr("p.opnsense.diensten.cron_geplande_taken"),
    search: "cron/settings/searchJobs",
    base: "cron/settings",
    x: tr("common.job"),
    root: "job",
    what: "cronjob",
    name: "description",
    cols: [
      ["minutes", tr("p.opnsense.diensten.min")],
      ["hours", tr("common.uur")],
      ["days", tr("common.dag")],
      ["command", tr("p.opnsense.diensten.opdracht")],
      ["description", tr("common.omschrijving")],
    ],
    fields: () => [
      { key: "enabled", label: tr("common.aan"), kind: "check" },
      { key: "minutes", label: tr("p.opnsense.diensten.minuten") },
      { key: "hours", label: tr("p.opnsense.diensten.uren") },
      { key: "days", label: tr("p.opnsense.diensten.dagen") },
      { key: "months", label: tr("p.opnsense.diensten.maanden") },
      { key: "weekdays", label: tr("p.opnsense.diensten.weekdagen") },
      { key: "command", label: tr("p.opnsense.diensten.opdracht"), hint: tr("p.opnsense.diensten.een_configd_actie_uit_de") },
      { key: "parameters", label: tr("p.opnsense.diensten.parameters") },
      { key: "description", label: tr("common.omschrijving"), wide: true },
    ],
    defaults: { enabled: "1", minutes: "0", hours: "*", days: "*", months: "*", weekdays: "*" },
  },
];
