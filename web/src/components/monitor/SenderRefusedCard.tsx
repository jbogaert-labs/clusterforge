"use client";

import { tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Card } from "@/components/ui";
import type { MonProxy } from "@/lib/monitor";
import { fmtLocale, tr } from "@/lib/tr";

// What the proxies did not accept on their sender port, with who sent it
// and why. A connection without a message (a port scan) is counted apart:
// no value was lost there. Follows senderStats in internal/monproxy.

export function SenderRefusedCard({ proxies }: { proxies: MonProxy[] }) {
  const rows = proxies
    .flatMap((p) =>
      (p.stats.sender_refused ?? []).map((r) => ({ ...r, proxy: p.name })),
    )
    .sort((a, b) => b.last_at.localeCompare(a.last_at));
  if (rows.length === 0) return null;
  return (
    <Card title={tr("p.monitor.refused_title")}>
      <p className="mb-2 text-sm text-slate-500">
        {tr("p.monitor.refused_desc", { n: 50 })}
      </p>
      <ul className="mb-3 text-sm">
        {proxies
          .filter((p) => p.stats.sender_port)
          .map((p) => (
            <li key={p.name}>
              {tr("p.monitor.refused_counts", {
                proxy: p.name,
                ok: p.stats.sender_received ?? 0,
                failed: p.stats.sender_failed ?? 0,
                invalid: p.stats.sender_invalid ?? 0,
              })}
            </li>
          ))}
      </ul>
      <div className="max-h-96 overflow-auto">
        <table className={tableClass}>
          <thead>
            <tr>
              <th className={thClass}>{tr("p.monitor.proxy")}</th>
              <th className={thClass}>{tr("p.monitor.refused_source")}</th>
              <th className={thClass}>{tr("p.monitor.host")}</th>
              <th className={thClass}>{tr("p.monitor.key")}</th>
              <th className={thClass}>{tr("p.monitor.refused_reason")}</th>
              <th className={thClass}>{tr("p.monitor.refused_count")}</th>
              <th className={thClass}>{tr("p.monitor.refused_last")}</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
            {rows.map((r) => (
              <tr key={[r.proxy, r.source, r.host, r.key, r.reason].join("|")}>
                <td className={tdClass}>{r.proxy}</td>
                <td className={`${tdClass} font-mono text-xs`}>
                  {r.source || "—"}
                </td>
                <td className={tdClass}>{r.host || "—"}</td>
                <td className={`${tdClass} font-mono text-xs`}>
                  {r.key || "—"}
                </td>
                <td className={tdClass}>
                  {tr(`p.monitor.refused_${r.reason}`)}
                </td>
                <td className={tdClass}>{r.count}</td>
                <td className={tdClass}>
                  {new Date(r.last_at).toLocaleString(fmtLocale())}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </Card>
  );
}
