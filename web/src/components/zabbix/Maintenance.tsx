"use client";

import Link from "next/link";
import { Alert, Button, Card } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { useIsAdmin } from "@/lib/inventory";
import { useSetZabbixMaintenance, useZabbixMaintenance } from "@/lib/zabbixMonitoring";
import { tr, fmtLocale } from "@/lib/tr";

const fmt = new Intl.DateTimeFormat(fmtLocale(), { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" });

// MaintenanceCard: onderhoud van ClusterForge doorzetten naar Zabbix (M6).
export function MaintenanceCard() {
  const q = useZabbixMaintenance();
  const set = useSetZabbixMaintenance();
  const isAdmin = useIsAdmin();
  const m = q.data;
  return (
    <Card title={tr("c.zabbix.maintenance.onderhoud_naar_zabbix")}>
      <div className="flex flex-wrap items-start justify-between gap-3">
        <p className="max-w-3xl text-sm text-slate-600 dark:text-slate-400">
          {tr("c.zabbix.maintenance.zet_je_een_node_in")}</p>
        {m && (
          <span
            className={`inline-flex items-center gap-2 rounded-full px-2.5 py-0.5 text-xs font-medium ${
              m.sync ? "bg-emerald-50 text-emerald-700 dark:bg-emerald-950 dark:text-emerald-300" : "bg-slate-100 text-slate-600 dark:bg-slate-800 dark:text-slate-300"
            }`}
          >
            <span className={`size-1.5 rounded-full ${m.sync ? "bg-emerald-500" : "bg-slate-400"}`} aria-hidden />
            {m.sync ? tr("common.aan") : tr("common.uit_2")}
          </span>
        )}
      </div>
      {q.isError && <Alert>{q.error instanceof ApiError ? q.error.message : tr("common.er_ging_iets_mis")}</Alert>}
      {m && (
        <div className="mt-3 space-y-3">
          {m.error && <Alert>{m.error}</Alert>}
          {set.isError && <Alert>{set.error instanceof ApiError ? set.error.message : tr("common.er_ging_iets_mis")}</Alert>}
          {m.active.length > 0 ? (
            <ul className="divide-y divide-slate-100 text-sm dark:divide-slate-800">
              {m.active.map((a) => (
                <li key={a.node_id} className="flex flex-wrap items-center justify-between gap-x-3 py-1.5">
                  <Link href={`/nodes/detail?id=${a.node_id}`} className="font-medium text-brand-700 hover:underline dark:text-sky-300">
                    {a.hostname}
                  </Link>
                  <span className="text-xs text-slate-500">
                    {tr("c.zabbix.maintenance.in_onderhoud_sinds")}{" "}{fmt.format(new Date(a.created_at))}{tr("c.zabbix.maintenance.loopt_tot")}{" "}{fmt.format(new Date(a.active_till))}
                  </span>
                </li>
              ))}
            </ul>
          ) : (
            m.sync && <p className="text-sm text-slate-500">{tr("c.zabbix.maintenance.nu_staat_geen_enkele_node")}</p>
          )}
          {isAdmin && (
            <div className="flex flex-wrap items-center gap-3">
              <Button variant={m.sync ? "secondary" : "primary"} disabled={set.isPending} onClick={() => set.mutate(!m.sync)}>
                {set.isPending ? tr("common.bezig_3") : m.sync ? tr("common.uitzetten") : tr("common.aanzetten")}
              </Button>
              <span className="text-xs text-slate-500">
                {m.sync ? tr("c.zabbix.maintenance.uitzetten_haalt_de_onderhouden_van") : tr("c.zabbix.maintenance.het_api_token_heeft_daarvoor")}
                {m.updated_by && <> {" "}{tr("c.zabbix.maintenance.laatst_gewijzigd_door", { updated_by: m.updated_by })}</>}
              </span>
            </div>
          )}
        </div>
      )}
    </Card>
  );
}
