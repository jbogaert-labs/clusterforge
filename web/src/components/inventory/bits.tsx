import type { ReactNode } from "react";
import { Alert, Badge } from "@/components/ui";
import { connections, envInfo, lifecycleInfo, statuses, type AgentSummary, type Status } from "@/lib/inventory";
import { tr, fmtLocale, hours } from "@/lib/tr";

export function EnvBadge({ env }: { env: string }) {
  const e = envInfo(env);
  return <Badge tone={e.tone}>{e.label}</Badge>;
}

export function LifecycleBadge({ lifecycle }: { lifecycle: string }) {
  const l = lifecycleInfo(lifecycle);
  return <Badge tone={l.tone}>{l.label}</Badge>;
}

// StatusBadge toont de berekende status; de reden staat in de tooltip.
export function StatusBadge({ status, reason }: { status: Status; reason?: string }) {
  const st = statuses[status] ?? statuses.unknown;
  return (
    <span title={[st.impact, reason].filter(Boolean).join(": ") || undefined}>
      <Badge tone={st.tone}>
        <span className="mr-1 inline-block size-1.5 rounded-full bg-current" aria-hidden />
        {st.label}
      </Badge>
    </span>
  );
}

const sinceFmt = new Intl.DateTimeFormat(fmtLocale(), { dateStyle: "short", timeStyle: "short" });

// StatusNote legt uit waarom iets niet gezond is, met sinds wanneer.
export function StatusNote({ status, reason, since }: { status: Status; reason: string; since: string | null }) {
  if (status === "healthy" || status === "unknown" || !reason) return null;
  const st = statuses[status];
  return (
    <Alert kind={status === "degraded" ? "info" : "error"}>
      <span className="font-medium">
        {st.impact}. {st.label}
      </span>
      {since && <span> {" "}{tr("common.sinds_2")}{" "}{sinceFmt.format(new Date(since))}</span>}: {reason}
    </Alert>
  );
}

export function GrafanaButton({ href }: { href: string | null }) {
  if (!href) return null;
  return (
    <a href={href} target="_blank" rel="noreferrer" className="text-sm font-medium text-brand-600 hover:underline dark:text-brand-500">
      {tr("c.inventory.bits.openen_in_grafana")}</a>
  );
}

export function AgentBadge({ agent }: { agent: AgentSummary | null }) {
  if (!agent) return <Badge>{tr("common.geen_agent")}</Badge>;
  const c = connections[agent.connection];
  return (
    <Badge tone={c.tone}>
      <span className="mr-1 inline-block size-1.5 rounded-full bg-current" aria-hidden />
      {c.label}
    </Badge>
  );
}

export function formatBytes(n: number) {
  const units = ["B", "KB", "MB", "GB", "TB", "PB"];
  let i = 0;
  while (n >= 1024 && i < units.length - 1) {
    n /= 1024;
    i++;
  }
  return `${n.toLocaleString(fmtLocale(), { maximumFractionDigits: n < 10 && i > 0 ? 1 : 0 })} ${units[i]}`;
}

export function formatDuration(seconds: number) {
  const d = Math.floor(seconds / 86400);
  const h = Math.floor((seconds % 86400) / 3600);
  const m = Math.floor((seconds % 3600) / 60);
  if (d > 0) return `${d} d ${hours(h)}`;
  if (h > 0) return `${hours(h)} ${m} min`;
  return `${m} min`;
}

// ago zegt hoe lang geleden iets was, in gewone woorden.
export function ago(iso: string | null | undefined, now = Date.now()) {
  if (!iso) return tr("common.nooit");
  const s = Math.max(0, Math.round((now - new Date(iso).getTime()) / 1000));
  if (s < 60) return tr("common.f.s_geleden", { n: s });
  if (s < 3600) return tr("common.f.min_geleden", { n: Math.floor(s / 60) });
  if (s < 86400) return tr("common.f.u_geleden", { n: Math.floor(s / 3600) });
  return tr("common.f.d_geleden", { n: Math.floor(s / 86400) });
}

export function Tags({ tags }: { tags: string[] }) {
  if (tags.length === 0) return null;
  return (
    <span className="inline-flex flex-wrap gap-1">
      {tags.map((t) => (
        <Badge key={t}>{t}</Badge>
      ))}
    </span>
  );
}

// QueryState toont laden of een fout zolang er geen data is.
export function QueryState({ q, children }: { q: { isLoading: boolean; isError: boolean; error: unknown }; children: ReactNode }) {
  if (q.isLoading) return <p className="text-sm text-slate-500">{tr("common.laden")}</p>;
  if (q.isError) return <Alert>{q.error instanceof Error ? q.error.message : tr("common.laden_mislukt")}</Alert>;
  return <>{children}</>;
}

export function Empty({ children }: { children: ReactNode }) {
  return (
    <div className="rounded-lg border border-dashed border-slate-300 px-6 py-10 text-center text-sm text-slate-500 dark:border-slate-700">
      {children}
    </div>
  );
}

export const tableClass = "w-full text-left text-sm";
export const thClass = "px-3 py-2 text-xs font-medium uppercase tracking-wide text-slate-500";
export const tdClass = "px-3 py-2 align-top";
