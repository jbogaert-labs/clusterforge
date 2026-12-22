"use client";

import Link from "next/link";
import { useMemo, useState, type FormEvent } from "react";
import { TimeChart } from "@/components/charts/TimeChart";
import { Empty, QueryState } from "@/components/inventory/bits";
import { Modal } from "@/components/Modal";
import { SeverityBadge } from "@/components/monitor/bits";
import {
  Alert,
  Badge,
  Button,
  Field,
  Input,
  Select,
  Textarea,
} from "@/components/ui";
import { useClusters } from "@/lib/inventory";
import {
  type MonDashboard,
  type MonDashboardInput,
  type MonGraphRange,
  type MonWidget,
  monApi,
  useMonGraph,
  useMonHosts,
  useMonMutation,
  useMonProblems,
  useMonValues,
} from "@/lib/monitor";
import { fmtLocale, tr } from "@/lib/tr";

// The dashboard panels that read from the pages' own API rather than
// through the panel queries: problems, a graph or last value of one item,
// host and cluster status, and text. Also the dialog for a new dashboard.

type WidgetType = MonWidget["type"];
const widgetTypes: WidgetType[] = ["problems", "graph", "value", "hosts", "clusters", "text"];
const ranges: MonGraphRange[] = ["1h", "6h", "1d", "7d", "30d", "90d", "1y", "2y"];
const widths = [3, 4, 6, 8, 12];

export function NewDashboard({
  onClose,
  onMade,
}: {
  onClose: () => void;
  onMade: (id: string) => void;
}) {
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const m = useMonMutation((b: MonDashboardInput) => monApi.createDashboard(b));
  const submit = (e: FormEvent) => {
    e.preventDefault();
    m.mutate(
      { name, description, widgets: starterWidgets() },
      {
        onSuccess: (d) => {
          onMade((d as MonDashboard).id);
          onClose();
        },
      },
    );
  };
  return (
    <Modal title={tr("p.monitor.dash_add")} onClose={onClose}>
      <form className="space-y-4" onSubmit={submit}>
        <Field label={tr("p.monitor.dash_name")} htmlFor="db-name">
          <Input
            id="db-name"
            value={name}
            required
            maxLength={128}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field label={tr("p.monitor.dash_description")} htmlFor="db-desc">
          <Textarea
            id="db-desc"
            rows={2}
            value={description}
            onChange={(e) => setDescription(e.target.value)}
          />
        </Field>
        <p className="text-sm text-slate-600 dark:text-slate-300">
          {tr("p.monitor.dash_starter")}
        </p>
        {m.error && <Alert>{m.error.message}</Alert>}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}
          </Button>
          <Button type="submit" disabled={m.isPending}>
            {tr("common.opslaan")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}

// starterWidgets fill a new dashboard with the overview most people want.
function starterWidgets(): MonWidget[] {
  return [
    { id: "problems", type: "problems", title: "", x: 0, y: 0, w: 8, h: 9, config: { min_severity: 2, limit: 20 } },
    { id: "clusters", type: "clusters", title: "", x: 8, y: 0, w: 4, h: 9, config: {} },
    { id: "hosts", type: "hosts", title: "", x: 0, y: 9, w: 12, h: 6, config: {} },
  ];
}

export function newID(): string {
  return Math.random().toString(36).slice(2, 10);
}

export function WidgetModal({
  widget,
  onClose,
  onSave,
}: {
  widget: MonWidget | null;
  onClose: () => void;
  onSave: (w: MonWidget) => void;
}) {
  const hosts = useMonHosts();
  const clusters = useClusters();
  const [w, setW] = useState<MonWidget>(
    widget ?? { id: newID(), type: "problems", title: "", w: 4, h: 6, config: {} },
  );
  const values = useMonValues(
    w.type === "graph" || w.type === "value" ? (w.config.host_id ?? null) : null,
  );
  const conf = (p: Partial<MonWidget["config"]>) =>
    setW({ ...w, config: { ...w.config, ...p } });
  const needsItem = w.type === "graph" || w.type === "value";
  const submit = (e: FormEvent) => {
    e.preventDefault();
    onSave(w);
  };
  return (
    <Modal
      title={widget ? tr("p.monitor.dash_edit_widget") : tr("p.monitor.dash_add_widget")}
      onClose={onClose}
    >
      <form className="space-y-4" onSubmit={submit}>
        <Field label={tr("p.monitor.dash_widget_type")} htmlFor="wg-type">
          <Select
            id="wg-type"
            value={w.type}
            onChange={(e) =>
              setW({ ...w, type: e.target.value as WidgetType, config: {} })
            }
          >
            {widgetTypes.map((t) => (
              <option key={t} value={t}>
                {tr(`p.monitor.widget_${t}`)}
              </option>
            ))}
          </Select>
        </Field>
        <Field label={tr("p.monitor.dash_widget_title")} htmlFor="wg-title">
          <Input
            id="wg-title"
            value={w.title}
            maxLength={128}
            placeholder={tr(`p.monitor.widget_${w.type}`)}
            onChange={(e) => setW({ ...w, title: e.target.value })}
          />
        </Field>
        <div className="flex gap-3">
          <Field label={tr("p.monitor.dash_widget_width")} htmlFor="wg-w">
            <Select
              id="wg-w"
              value={w.w}
              onChange={(e) => setW({ ...w, w: Number(e.target.value) })}
            >
              {widths.map((n) => (
                <option key={n} value={n}>
                  {n}/12
                </option>
              ))}
            </Select>
          </Field>
          <Field label={tr("p.monitor.dash_widget_height")} htmlFor="wg-h">
            <Select
              id="wg-h"
              value={w.h}
              onChange={(e) => setW({ ...w, h: Number(e.target.value) })}
            >
              {[3, 6, 9, 12].map((n) => (
                <option key={n} value={n}>
                  {n / 3}
                </option>
              ))}
            </Select>
          </Field>
        </div>
        {needsItem && (
          <>
            <Field label={tr("p.monitor.host")} htmlFor="wg-host">
              <Select
                id="wg-host"
                value={w.config.host_id ?? ""}
                required
                onChange={(e) => conf({ host_id: e.target.value, key: "" })}
              >
                <option value="">{tr("p.monitor.remedy_choose")}</option>
                {(hosts.data ?? []).map((h) => (
                  <option key={h.id} value={h.id}>
                    {h.name}
                  </option>
                ))}
              </Select>
            </Field>
            <Field label={tr("p.monitor.dash_widget_item")} htmlFor="wg-key">
              <Select
                id="wg-key"
                value={w.config.key ?? ""}
                required
                onChange={(e) => conf({ key: e.target.value })}
              >
                <option value="">{tr("p.monitor.remedy_choose")}</option>
                {(values.data ?? []).map((v) => (
                  <option key={v.key} value={v.key}>
                    {v.key}
                  </option>
                ))}
              </Select>
            </Field>
            <Field label={tr("p.monitor.dash_widget_units")} htmlFor="wg-units">
              <Input
                id="wg-units"
                value={w.config.units ?? ""}
                maxLength={16}
                onChange={(e) => conf({ units: e.target.value })}
              />
            </Field>
          </>
        )}
        {w.type === "graph" && (
          <Field label={tr("p.monitor.graph_range")} htmlFor="wg-range">
            <Select
              id="wg-range"
              value={w.config.range ?? "1d"}
              onChange={(e) => conf({ range: e.target.value as MonGraphRange })}
            >
              {ranges.map((r) => (
                <option key={r} value={r}>
                  {r}
                </option>
              ))}
            </Select>
          </Field>
        )}
        {(w.type === "problems" || w.type === "hosts") && (
          <>
            {w.type === "problems" && (
              <Field label={tr("p.monitor.action_min_severity")} htmlFor="wg-sev">
                <Select
                  id="wg-sev"
                  value={w.config.min_severity ?? 0}
                  onChange={(e) => conf({ min_severity: Number(e.target.value) })}
                >
                  {[0, 1, 2, 3, 4, 5].map((n) => (
                    <option key={n} value={n}>
                      {tr(`p.monitor.sev_${n}`)}
                    </option>
                  ))}
                </Select>
              </Field>
            )}
            <Field label={tr("p.monitor.action_clusters")} htmlFor="wg-cluster">
              <Select
                id="wg-cluster"
                value={w.config.cluster_id ?? ""}
                onChange={(e) =>
                  conf({ cluster_id: e.target.value || undefined })
                }
              >
                <option value="">{tr("p.monitor.dash_all_clusters")}</option>
                {(clusters.data ?? []).map((c) => (
                  <option key={c.id} value={c.id}>
                    {c.name}
                  </option>
                ))}
              </Select>
            </Field>
            <Field
              label={tr("p.monitor.dash_widget_tag")}
              htmlFor="wg-tag"
              hint={tr("p.monitor.dash_widget_tag_hint")}
            >
              <Input
                id="wg-tag"
                value={w.config.tag ?? ""}
                placeholder="env=prod"
                onChange={(e) => conf({ tag: e.target.value })}
              />
            </Field>
          </>
        )}
        {w.type === "text" && (
          <Field label={tr("p.monitor.dash_widget_text")} htmlFor="wg-text">
            <Textarea
              id="wg-text"
              rows={5}
              maxLength={4000}
              value={w.config.text ?? ""}
              onChange={(e) => conf({ text: e.target.value })}
            />
          </Field>
        )}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}
          </Button>
          <Button type="submit">{tr("common.opslaan")}</Button>
        </div>
      </form>
    </Modal>
  );
}

// tagMatch: "tag" or "tag=value" against a list of tags.
function tagMatch(filter: string | undefined, tags: { tag: string; value: string }[]) {
  if (!filter) return true;
  const i = filter.indexOf("=");
  const tag = (i < 0 ? filter : filter.slice(0, i)).trim();
  const value = i < 0 ? "" : filter.slice(i + 1).trim();
  return tags.some((t) => t.tag === tag && (value === "" || t.value === value));
}

export function WidgetBody({ w }: { w: MonWidget }) {
  switch (w.type) {
    case "problems":
      return <ProblemsWidget w={w} />;
    case "graph":
      return <GraphWidget w={w} />;
    case "value":
      return <ValueWidget w={w} />;
    case "hosts":
      return <HostsWidget w={w} />;
    case "clusters":
      return <ClustersWidget />;
    default:
      return (
        <p className="whitespace-pre-wrap text-sm text-slate-700 dark:text-slate-200">
          {w.config.text}
        </p>
      );
  }
}

function ProblemsWidget({ w }: { w: MonWidget }) {
  const q = useMonProblems(false);
  const list = (q.data ?? [])
    .filter(
      (p) =>
        p.severity >= (w.config.min_severity ?? 0) &&
        (!w.config.cluster_id || p.cluster_id === w.config.cluster_id) &&
        tagMatch(w.config.tag, p.tags),
    )
    .sort((a, b) => b.severity - a.severity || b.opened_at.localeCompare(a.opened_at))
    .slice(0, w.config.limit ?? 20);
  return (
    <QueryState q={q}>
      {list.length === 0 ? (
        <p className="text-sm text-emerald-700 dark:text-emerald-400">
          {tr("p.monitor.dash_no_problems")}
        </p>
      ) : (
        <ul className="space-y-1.5 text-sm">
          {list.map((p) => (
            <li key={p.id} className="flex items-start gap-2">
              <SeverityBadge severity={p.severity} />
              <Link
                href="/monitor/problems"
                className="min-w-0 flex-1 truncate hover:underline"
              >
                {p.name}
              </Link>
              <span className="shrink-0 text-xs text-slate-500">
                {p.host_name || p.cluster_name}
              </span>
              {p.acknowledged_at && <Badge tone="slate">✓</Badge>}
            </li>
          ))}
        </ul>
      )}
    </QueryState>
  );
}

function GraphWidget({ w }: { w: MonWidget }) {
  const host = w.config.host_id ?? "";
  const key = w.config.key ?? "";
  const q = useMonGraph(host, key, w.config.range ?? "1d");
  const g = q.data;
  const chart = useMemo(() => {
    if (!g) return null;
    return {
      ts: g.points.map((p) => p.t),
      series: [{ label: key, values: g.points.map((p) => p.v) as (number | null)[] }],
      markers: g.markers.map((m) => ({
        at: Math.floor(new Date(m.at).getTime() / 1000),
        color: m.kind === "problem" ? "#dc2626" : "#2563eb",
      })),
    };
  }, [g, key]);
  const units = w.config.units ?? "";
  const fmt = (v: number) =>
    `${v.toLocaleString(fmtLocale(), { maximumFractionDigits: Math.abs(v) < 10 ? 2 : 1 })}${units ? ` ${units}` : ""}`;
  return (
    <QueryState q={q}>
      {chart && chart.ts.length > 0 ? (
        <TimeChart
          timestamps={chart.ts}
          series={chart.series}
          unit="count"
          height={Math.max(100, w.h * 40 - 40)}
          markers={chart.markers}
          format={fmt}
          formatKey={units}
        />
      ) : (
        <Empty>{tr("p.monitor.graph_empty")}</Empty>
      )}
    </QueryState>
  );
}

function ValueWidget({ w }: { w: MonWidget }) {
  const q = useMonValues(w.config.host_id ?? null);
  const hosts = useMonHosts();
  const v = q.data?.find((x) => x.key === w.config.key);
  const host = hosts.data?.find((h) => h.id === w.config.host_id);
  return (
    <QueryState q={q}>
      <div className="flex h-full flex-col justify-center">
        <div className="text-3xl font-semibold tabular-nums">
          {v ? (v.mapped || v.value) : "—"}
          {v && w.config.units && (
            <span className="ml-1 text-base font-normal text-slate-500">
              {w.config.units}
            </span>
          )}
        </div>
        <div className="mt-1 text-xs text-slate-500">
          {host?.name} · <span className="font-mono">{w.config.key}</span>
          {v?.error && <span className="text-red-600"> · {v.error}</span>}
          {v?.not_applicable && (
            <span>
              {" · "}
              {tr("p.monitor.not_applicable", { why: v.not_applicable })}
            </span>
          )}
        </div>
      </div>
    </QueryState>
  );
}

function HostsWidget({ w }: { w: MonWidget }) {
  const hosts = useMonHosts();
  const problems = useMonProblems(false);
  const worst = new Map<string, number>();
  for (const p of problems.data ?? []) {
    if (!p.host_id || p.suppressed) continue;
    worst.set(p.host_id, Math.max(worst.get(p.host_id) ?? -1, p.severity));
  }
  const list = (hosts.data ?? []).filter(
    (h) =>
      h.enabled &&
      (!w.config.cluster_id || h.cluster_id === w.config.cluster_id) &&
      tagMatch(w.config.tag, h.tags),
  );
  const tone = (s: number | undefined) =>
    s === undefined
      ? "bg-emerald-500"
      : s >= 4
        ? "bg-red-600"
        : s >= 2
          ? "bg-amber-500"
          : "bg-sky-500";
  return (
    <QueryState q={hosts}>
      <div className="flex flex-wrap gap-1.5">
        {list.map((h) => {
          const s = worst.get(h.id);
          return (
            <Link
              key={h.id}
              href={`/monitor/latest?host=${h.id}`}
              title={
                s === undefined
                  ? h.name
                  : `${h.name}: ${tr(`p.monitor.sev_${s}`)}`
              }
              className="flex items-center gap-1.5 rounded border border-slate-200 px-2 py-1 text-xs hover:bg-slate-50 dark:border-slate-700 dark:hover:bg-slate-800"
            >
              <span className={`inline-block h-2.5 w-2.5 rounded-full ${tone(s)}`} />
              {h.name}
            </Link>
          );
        })}
      </div>
    </QueryState>
  );
}

function ClustersWidget() {
  const problems = useMonProblems(false);
  const hosts = useMonHosts();
  const rows = useMemo(() => {
    const by = new Map<string, { hosts: number; open: number; worst: number }>();
    for (const h of hosts.data ?? []) {
      const k = h.cluster_name || tr("p.monitor.dash_no_cluster");
      const r = by.get(k) ?? { hosts: 0, open: 0, worst: -1 };
      r.hosts++;
      by.set(k, r);
    }
    for (const p of problems.data ?? []) {
      if (p.suppressed) continue;
      const k = p.cluster_name || tr("p.monitor.dash_no_cluster");
      const r = by.get(k) ?? { hosts: 0, open: 0, worst: -1 };
      r.open++;
      r.worst = Math.max(r.worst, p.severity);
      by.set(k, r);
    }
    return [...by.entries()].sort((a, b) => b[1].worst - a[1].worst || a[0].localeCompare(b[0]));
  }, [hosts.data, problems.data]);
  return (
    <QueryState q={hosts}>
      <ul className="space-y-1.5 text-sm">
        {rows.map(([name, r]) => (
          <li key={name} className="flex items-center gap-2">
            <span className="min-w-0 flex-1 truncate">{name}</span>
            <span className="text-xs text-slate-500">
              {tr("p.monitor.dash_hosts_n", { n: r.hosts })}
            </span>
            {r.open > 0 ? (
              <SeverityBadge severity={r.worst} />
            ) : (
              <Badge tone="green">{tr("p.monitor.dash_ok")}</Badge>
            )}
          </li>
        ))}
      </ul>
    </QueryState>
  );
}
