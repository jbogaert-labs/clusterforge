"use client";

import { useQuery } from "@tanstack/react-query";
import { Badge, Card } from "@/components/ui";
import { formatWhen } from "@/lib/docs";
import { call } from "@/lib/replace";
import { tr, fmtLocale, fmtDec } from "@/lib/tr";

// Backlog 83: de traagste API-routes sinds de start van deze server, uit
// dezelfde meting als /metrics. Alleen voor beheerders.

type Route = {
  method: string;
  route: string;
  count: number;
  avg_ms: number;
  p95_ms: number;
  errors: number;
};

const ms = (v: number) =>
  v >= 1000
    ? `${fmtDec((v / 1000), 1)} s`
    : `${Math.round(v)} ms`;

export function SlowRoutesCard() {
  const q = useQuery({
    queryKey: ["self", "routes"],
    queryFn: () =>
      call<{
        since: string;
        routes: Route[];
        failing?: { route: string; total: number; errors: number }[];
        metrics_read?: { at: string; token: string };
      }>("GET", "/self/routes"),
    refetchInterval: 60_000,
  });
  const d = q.data;
  return (
    <Card title={tr("c.settings.slowroutescard.traagste_api_routes")}>
      <div className="space-y-3 text-sm">
        <p className="text-slate-600 dark:text-slate-400">
          {tr("c.settings.slowroutescard.hoe_lang_de_api_gemiddeld")}{d && ` (${formatWhen(d.since)})`}{tr("c.settings.slowroutescard.routes_met_minder_dan_vijf")}</p>
        {d && (
          <p className="text-xs text-slate-500">
            {d.metrics_read
              ? tr("c.settings.slowroutescard.metrics_laatst_gelezen_met_token", { formatWhen: formatWhen(d.metrics_read.at), token: d.metrics_read.token })
              : tr("c.settings.slowroutescard.metrics_werd_sinds_de_start")}
          </p>
        )}
        {d && (d.failing ?? []).length > 0 && (
          <div>
            <h4 className="mb-1 font-medium">{tr("c.settings.slowroutescard.serverfouten_het_laatste_uur")}</h4>
            <ul className="space-y-1">
              {d.failing!.map((f) => (
                <li key={f.route} className="flex flex-wrap items-center gap-2">
                  <Badge
                    tone={
                      f.errors >= 10 && f.errors * 5 >= f.total
                        ? "red"
                        : "amber"
                    }
                  >
                    {tr("c.settings.slowroutescard.van", { errors: f.errors, total: f.total })}
                  </Badge>
                  <code className="font-mono text-xs break-all">{f.route}</code>
                </li>
              ))}
            </ul>
            <p className="mt-1 text-xs text-slate-500">
              {tr("c.settings.slowroutescard.rood_is_wat_ook_in")}</p>
          </div>
        )}
        {d && d.routes.length === 0 && (
          <p className="text-slate-500">{tr("c.settings.slowroutescard.nog_te_weinig_aanvragen")}</p>
        )}
        {d && d.routes.length > 0 && (
          <div className="overflow-x-auto">
            <table className="w-full text-left text-sm">
              <thead className="text-xs text-slate-500">
                <tr>
                  <th className="py-1 pr-3 font-medium">{tr("c.settings.slowroutescard.route")}</th>
                  <th className="py-1 pr-3 font-medium">{tr("common.aanvragen")}</th>
                  <th className="py-1 pr-3 font-medium">{tr("c.settings.slowroutescard.gemiddeld")}</th>
                  <th className="py-1 pr-3 font-medium">{tr("c.settings.slowroutescard.n95_binnen")}</th>
                  <th className="py-1 pr-3 font-medium">{tr("c.settings.slowroutescard.fouten_5xx")}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {d.routes.map((r) => (
                  <tr key={`${r.method} ${r.route}`}>
                    <td className="py-1.5 pr-3">
                      <code className="font-mono text-xs break-all">
                        {r.method} {r.route}
                      </code>
                    </td>
                    <td className="py-1.5 pr-3">
                      {r.count.toLocaleString(fmtLocale())}
                    </td>
                    <td className="py-1.5 pr-3">
                      <Badge
                        tone={
                          r.avg_ms >= 2000
                            ? "red"
                            : r.avg_ms >= 500
                              ? "amber"
                              : "slate"
                        }
                      >
                        {ms(r.avg_ms)}
                      </Badge>
                    </td>
                    <td className="py-1.5 pr-3">
                      {r.p95_ms < 0 ? tr("c.settings.slowroutescard.meer_dan_10_s") : ms(r.p95_ms)}
                    </td>
                    <td className="py-1.5 pr-3">
                      {r.errors > 0 ? (
                        <Badge tone="red">{r.errors}</Badge>
                      ) : (
                        "0"
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>
    </Card>
  );
}
