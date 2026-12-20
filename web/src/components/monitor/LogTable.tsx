"use client";

import {
  Empty,
  tableClass,
  tdClass,
  thClass,
} from "@/components/inventory/bits";
import { Badge } from "@/components/ui";
import { tr } from "@/lib/tr";

// LogTable shows stored log lines (plugin monitoring-logs), newest first.
export function LogTable({ lines }: { lines: Record<string, string>[] }) {
  if (lines.length === 0) return <Empty>{tr("p.monitor.logs_none")}</Empty>;
  return (
    <div className="overflow-x-auto">
      <table className={tableClass}>
        <thead>
          <tr>
            <th className={thClass}>{tr("p.monitor.fw_time")}</th>
            <th className={thClass}>{tr("p.monitor.logs_node")}</th>
            <th className={thClass}>{tr("p.monitor.logs_level")}</th>
            <th className={thClass}>{tr("p.monitor.logs_message")}</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
          {lines.map((l, i) => (
            <tr key={`${l._time}-${i}`}>
              <td className={`${tdClass} whitespace-nowrap text-xs`}>
                {l._time ? new Date(l._time).toLocaleString() : "—"}
              </td>
              <td className={`${tdClass} text-xs`}>
                <div className="font-medium">{l.host}</div>
                <div className="text-slate-500">{l.app}</div>
              </td>
              <td className={tdClass}>
                {l.level && (
                  <Badge
                    tone={
                      l.level === "error"
                        ? "red"
                        : l.level === "warn"
                          ? "amber"
                          : "slate"
                    }
                  >
                    {l.level}
                  </Badge>
                )}
              </td>
              <td className={`${tdClass} break-all font-mono text-xs`}>
                {l._msg}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
