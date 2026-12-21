"use client";

import type { ReactNode } from "react";
import { Badge } from "@/components/ui";
import { severityLabel, severityTone } from "@/lib/monitor";
import { tr } from "@/lib/tr";

export function SourceBadge({ source }: { source: string }) {
  if (source === "builtin") return <Badge tone="blue">{tr("p.monitor.source_builtin")}</Badge>;
  if (source === "zabbix") return <Badge tone="amber">{tr("p.monitor.source_zabbix")}</Badge>;
  if (source === "nagios") return <Badge tone="amber">{tr("p.monitor.source_nagios")}</Badge>;
  return <Badge>{tr("p.monitor.source_custom")}</Badge>;
}

export function SeverityBadge({ severity }: { severity: number }) {
  return <Badge tone={severityTone(severity)}>{severityLabel(severity)}</Badge>;
}

// CardHead is a card title with buttons on the right.
export function CardHead({ title, actions }: { title: ReactNode; actions?: ReactNode }) {
  return (
    <span className="flex w-full flex-wrap items-center justify-between gap-2">
      <span>{title}</span>
      {actions}
    </span>
  );
}
