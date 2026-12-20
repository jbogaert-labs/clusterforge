"use client";

import Link from "next/link";
import { useMemo, useState, type FormEvent } from "react";
import { TimeChart } from "@/components/charts/TimeChart";
import { askConfirm } from "@/components/Confirm";
import { Empty, QueryState } from "@/components/inventory/bits";
import { Modal } from "@/components/Modal";
import { SeverityBadge } from "@/components/monitor/bits";
import { toast } from "@/components/Toast";
import {
  Alert,
  Badge,
  Button,
  Card,
  Field,
  Input,
  PageHeader,
  Select,
  Textarea,
} from "@/components/ui";
import { useClusters, useIsAdmin } from "@/lib/inventory";
import {
  type MonDashboard,
  type MonDashboardInput,
  type MonGraphRange,
  type MonWidget,
  monApi,
  useMonDashboards,
  useMonGraph,
  useMonHosts,
  useMonMutation,
  useMonProblems,
  useMonValues,
} from "@/lib/monitor";
import { fmtLocale, tr } from "@/lib/tr";

// Dashboards of the monitoring plugin: a grid of widgets (problems,
// graphs, last values, host and cluster status, text). Each widget reads
// from the API that already exists. Follows internal/monitor/dashboards.go.

type WidgetType = MonWidget["type"];
const widgetTypes: WidgetType[] = [
  "problems",
  "graph",
  "value",
  "hosts",
  "clusters",
  "text",
];
const ranges: MonGraphRange[] = ["1h", "6h", "1d", "7d", "30d", "90d", "1y", "2y"];
const widths = [3, 4, 6, 8, 12];

const colSpan: Record<number, string> = {
  1: "lg:col-span-1",
  2: "lg:col-span-2",
  3: "lg:col-span-3",
  4: "lg:col-span-4",
  5: "lg:col-span-5",
  6: "lg:col-span-6",
  7: "lg:col-span-7",
  8: "lg:col-span-8",
  9: "lg:col-span-9",
  10: "lg:col-span-10",
  11: "lg:col-span-11",
  12: "lg:col-span-12",
};
const rowHeight: Record<number, string> = {
  1: "min-h-[8rem]",
  2: "min-h-[16rem]",
  3: "min-h-[24rem]",
  4: "min-h-[32rem]",
  5: "min-h-[40rem]",
  6: "min-h-[48rem]",
  7: "min-h-[56rem]",
  8: "min-h-[64rem]",
};

function toInput(d: MonDashboard): MonDashboardInput {
  return {
    name: d.name,
    description: d.description,
    widgets: d.widgets,
    is_default: d.is_default,
  };
}

export default function MonitorDashboardsPage() {
  const admin = useIsAdmin();
  const q = useMonDashboards();
  const [pick, setPick] = useState<string | null>(null);
  const [editing, setEditing] = useState(false);
  const [creating, setCreating] = useState(false);
  const [widget, setWidget] = useState<MonWidget | "new" | null>(null);
  const save = useMonMutation((d: MonDashboard) =>
    monApi.updateDashboard(d.id, toInput(d)),
  );
  const del = useMonMutation((id: string) => monApi.deleteDashboard(id));
  const onErr = (err: Error) => toast(err.message, "error");
  const list = q.data ?? [];
  const current = list.find((d) => d.id === pick) ?? list[0] ?? null;
  const setWidgets = (widgets: MonWidget[]) =>
    current && save.mutate({ ...current, widgets }, { onError: onErr });
  const move = (i: number, by: number) => {
    if (!current) return;
    const ws = [...current.widgets];
    const j = i + by;
    if (j < 0 || j >= ws.length) return;
    [ws[i], ws[j]] = [ws[j], ws[i]];
    setWidgets(ws);
  };
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.monitor.dash_title")}
        description={tr("p.monitor.dash_desc")}
        actions={
          admin && (
            <div className="flex gap-2">
              {current && (
                <Button
                  variant={editing ? "primary" : "secondary"}
                  onClick={() => setEditing(!editing)}
                >
                  {editing ? tr("p.monitor.dash_done") : tr("common.bewerken")}
                </Button>
              )}
              <Button variant="secondary" onClick={() => setCreating(true)}>
                {tr("p.monitor.dash_add")}
              </Button>
            </div>
          )
        }
      />
      <QueryState q={q}>
        {list.length === 0 ? (
          <Card>
            <Empty>{tr("p.monitor.dash_none")}</Empty>
          </Card>
        ) : (
          <>
            <div className="flex flex-wrap items-center gap-2">
              {list.map((d) => (
                <button
                  key={d.id}
                  type="button"
                  onClick={() => setPick(d.id)}
                  aria-pressed={current?.id === d.id}
                  className={`rounded px-3 py-1.5 text-sm font-medium ${
                    current?.id === d.id
                      ? "bg-blue-600 text-white"
                      : "bg-slate-100 text-slate-700 hover:bg-slate-200 dark:bg-slate-800 dark:text-slate-200 dark:hover:bg-slate-700"
                  }`}
                >
                  {d.name}
                  {d.is_default && " ★"}
                </button>
              ))}
            </div>
            {current && (
              <>
                {current.description && (
                  <p className="text-sm text-slate-600 dark:text-slate-300">
                    {current.description}
                  </p>
                )}
                {editing && (
                  <div className="flex flex-wrap gap-2">
                    <Button onClick={() => setWidget("new")}>
                      {tr("p.monitor.dash_add_widget")}
                    </Button>
                    {!current.is_default && (
                      <Button
                        variant="secondary"
                        onClick={() =>
                          save.mutate(
                            { ...current, is_default: true },
                            { onError: onErr },
                          )
                        }
                      >
                        {tr("p.monitor.dash_make_default")}
                      </Button>
                    )}
                    <Button
                      variant="ghost"
                      onClick={async () => {
                        if (
                          !(await askConfirm(
                            tr("p.monitor.dash_confirm_delete", {
                              name: current.name,
                            }),
                            { danger: true },
                          ))
                        )
                          return;
                        del.mutate(current.id, {
                          onError: onErr,
                          onSuccess: () => {
                            setPick(null);
                            setEditing(false);
                          },
                        });
                      }}
                    >
                      {tr("p.monitor.dash_delete")}
                    </Button>
                  </div>
                )}
                {current.widgets.length === 0 ? (
                  <Card>
                    <Empty>{tr("p.monitor.dash_empty")}</Empty>
                  </Card>
                ) : (
                  <div className="grid grid-cols-1 gap-4 lg:grid-cols-12">
                    {current.widgets.map((w, i) => (
                      <div
                        key={w.id}
                        className={`${colSpan[w.w] ?? "lg:col-span-4"} ${rowHeight[w.h] ?? "min-h-[16rem]"} flex flex-col rounded-lg border border-slate-200 bg-white p-4 dark:border-slate-700 dark:bg-slate-900`}
                      >
                        <div className="mb-2 flex items-center justify-between gap-2">
                          <h2 className="truncate font-semibold">
                            {w.title || tr(`p.monitor.widget_${w.type}`)}
                          </h2>
                          {editing && (
                            <div className="flex shrink-0 gap-1">
                              <Button
                                variant="ghost"
                                aria-label={tr("p.monitor.dash_move_left")}
                                onClick={() => move(i, -1)}
                              >
                                ←
                              </Button>
                              <Button
                                variant="ghost"
                                aria-label={tr("p.monitor.dash_move_right")}
                                onClick={() => move(i, 1)}
                              >
                                →
                              </Button>
                              <Button variant="ghost" onClick={() => setWidget(w)}>
                                {tr("common.bewerken")}
                              </Button>
                              <Button
                                variant="ghost"
                                onClick={() =>
                                  setWidgets(
                                    current.widgets.filter((x) => x.id !== w.id),
                                  )
                                }
                              >
                                {tr("common.verwijderen")}
                              </Button>
                            </div>
                          )}
                        </div>
                        <div className="min-h-0 flex-1 overflow-auto">
                          <WidgetBody w={w} />
                        </div>
                      </div>
                    ))}
                  </div>
                )}
              </>
            )}
          </>
        )}
      </QueryState>
      {creating && <NewDashboard onClose={() => setCreating(false)} onMade={setPick} />}
      {widget && current && (
        <WidgetModal
          widget={widget === "new" ? null : widget}
          onClose={() => setWidget(null)}
          onSave={(w) => {
            const exists = current.widgets.some((x) => x.id === w.id);
            setWidgets(
              exists
                ? current.widgets.map((x) => (x.id === w.id ? w : x))
                : [...current.widgets, w],
            );
            setWidget(null);
          }}
        />
      )}
    </div>
  );
}

function NewDashboard({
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
    { id: "problems", type: "problems", title: "", w: 8, h: 3, config: { min_severity: 2, limit: 20 } },
    { id: "clusters", type: "clusters", title: "", w: 4, h: 3, config: {} },
    { id: "hosts", type: "hosts", title: "", w: 12, h: 2, config: {} },
  ];
}

function newID(): string {
  return Math.random().toString(36).slice(2, 10);
}

function WidgetModal({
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
    widget ?? { id: newID(), type: "problems", title: "", w: 4, h: 2, config: {} },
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
              {[1, 2, 3, 4].map((n) => (
                <option key={n} value={n}>
                  {n}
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

function WidgetBody({ w }: { w: MonWidget }) {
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
          height={Math.max(120, w.h * 110)}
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
