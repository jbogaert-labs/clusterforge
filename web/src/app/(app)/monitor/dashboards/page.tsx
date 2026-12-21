"use client";

import { usePathname, useRouter, useSearchParams } from "next/navigation";
import { Suspense, useCallback, useEffect, useMemo, useState, type FormEvent } from "react";
import { askConfirm } from "@/components/Confirm";
import { Empty, QueryState } from "@/components/inventory/bits";
import { Modal } from "@/components/Modal";
import { Grid } from "@/components/monitor/dash/Grid";
import { NewDashboard, WidgetBody, WidgetModal, newID } from "@/components/monitor/dash/Legacy";
import { PanelEditor } from "@/components/monitor/dash/PanelEditor";
import { QueryPanel, type PanelContext } from "@/components/monitor/dash/QueryPanel";
import { VariableBar, VariablesEditor } from "@/components/monitor/dash/Variables";
import { toast } from "@/components/Toast";
import { Alert, Button, Card, Field, Input, PageHeader, Select, Textarea } from "@/components/ui";
import {
  ALL,
  currentValues,
  isQueryPanel,
  legacyTypes,
  placeAll,
  queryTypes,
  refreshes,
  resolveWindow,
  timeRanges,
  durationMs,
  variableOptions,
  varsFromURL,
  viewURL,
  windowFromURL,
  withBoxes,
  zoomOut,
  type Option,
  type TimeWindow,
  type VarValues,
} from "@/lib/dashboards";
import { useClusters, useIsAdmin } from "@/lib/inventory";
import {
  type MonDashboard,
  type MonDashboardInput,
  type MonDashRefresh,
  type MonDashTimeRange,
  type MonVariable,
  type MonWidget,
  monApi,
  useMonDashboards,
  useMonHosts,
  useMonMutation,
} from "@/lib/monitor";
import { fmtLocale, tr } from "@/lib/tr";

// Dashboards of the monitoring plugin. Panels sit on a 12-column grid and
// are moved and resized by dragging. Chart panels (time series, stat,
// gauge, bar gauge, table, pie) read series through one query call; the
// older panels (problems, hosts, ...) read the API they always did.
// Variables, the time window and kiosk mode live in the address, so a view
// can be shared as a link. Follows internal/monitor/dashboards.go.

function toInput(d: MonDashboard): MonDashboardInput {
  return {
    name: d.name,
    description: d.description,
    widgets: d.widgets,
    is_default: d.is_default,
    variables: d.variables ?? [],
    time_range: d.time_range,
    refresh: d.refresh,
  };
}

export default function MonitorDashboardsPage() {
  return (
    <Suspense>
      <Dashboards />
    </Suspense>
  );
}

function Dashboards() {
  const admin = useIsAdmin();
  const router = useRouter();
  const path = usePathname();
  const params = useSearchParams();
  const q = useMonDashboards();
  const hostsQ = useMonHosts();
  const clustersQ = useClusters();
  const [editing, setEditing] = useState(false);
  const [creating, setCreating] = useState(false);
  const [importing, setImporting] = useState(false);
  const [adding, setAdding] = useState(false);
  const [varsOpen, setVarsOpen] = useState(false);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [panel, setPanel] = useState<MonWidget | null>(null);
  const [now, setNow] = useState(() => Date.now());
  const save = useMonMutation((d: MonDashboard) => monApi.updateDashboard(d.id, toInput(d)));
  const create = useMonMutation((d: MonDashboardInput) => monApi.createDashboard(d));
  const del = useMonMutation((id: string) => monApi.deleteDashboard(id));
  const onErr = (err: Error) => toast(err.message, "error");

  const list = useMemo(() => q.data ?? [], [q.data]);
  const pick = params.get("d");
  const current = list.find((d) => d.id === pick) ?? list.find((d) => d.is_default) ?? list[0] ?? null;
  const kiosk = params.get("kiosk") === "1";
  const defaultRange = current?.time_range ?? "6h";
  const window: TimeWindow = useMemo(() => windowFromURL(params) ?? { rel: defaultRange }, [params, defaultRange]);
  const urlVars = useMemo(() => varsFromURL(params), [params]);

  const hosts = useMemo(() => hostsQ.data ?? [], [hostsQ.data]);
  const clusters = useMemo(() => clustersQ.data ?? [], [clustersQ.data]);
  const options = useCallback((v: MonVariable): Option[] => variableOptions(v, hosts, clusters), [hosts, clusters]);
  const vars = useMemo(() => current?.variables ?? [], [current]);
  const values = useMemo(() => currentValues(vars, urlVars, options), [vars, urlVars, options]);

  const go = useCallback(
    (p: { id?: string; t?: TimeWindow | null; values?: VarValues; kiosk?: boolean }) => {
      const id = p.id ?? current?.id;
      if (!id) return;
      setNow(Date.now());
      const t = p.t === null ? { rel: list.find((d) => d.id === id)?.time_range ?? "6h" } : (p.t ?? window);
      router.replace(viewURL(path, id, t, p.values ?? (p.id && p.id !== current?.id ? {} : values), p.kiosk ?? kiosk));
    },
    [current, list, window, values, kiosk, path, router],
  );

  // A relative window moves along with the refresh.
  const refresh = (current?.refresh ?? "1m") as MonDashRefresh;
  const refreshMs = refresh === "off" ? 0 : durationMs(refresh);
  useEffect(() => {
    if (!refreshMs || !("rel" in window)) return;
    const t = setInterval(() => setNow(Date.now()), refreshMs);
    return () => clearInterval(t);
  }, [refreshMs, window]);
  const { from, to } = useMemo(() => resolveWindow(window, now), [window, now]);

  const ctx: PanelContext = useMemo(
    () => ({ from, to, values, vars, hosts, options, refreshMs, onZoom: (f, t) => go({ t: { from: f, to: t } }) }),
    [from, to, values, vars, hosts, options, refreshMs, go],
  );

  const update = (d: MonDashboard) => save.mutate(d, { onError: onErr });
  const setWidgets = (widgets: MonWidget[]) => current && update({ ...current, widgets });
  const boxes = useMemo(() => placeAll(current?.widgets ?? []), [current]);

  const savePanel = (w: MonWidget) => {
    if (!current) return;
    const exists = current.widgets.some((x) => x.id === w.id);
    if (exists) setWidgets(current.widgets.map((x) => (x.id === w.id ? w : x)));
    else {
      // A new panel goes below the others.
      const bottom = boxes.reduce((m, b) => Math.max(m, b.y + b.h), 0);
      setWidgets([...current.widgets, { ...w, x: 0, y: bottom }]);
    }
    setPanel(null);
  };
  const duplicatePanel = (w: MonWidget) => {
    if (!current) return;
    const bottom = boxes.reduce((m, b) => Math.max(m, b.y + b.h), 0);
    setWidgets([...current.widgets, { ...structuredClone(w), id: newID(), x: w.x ?? 0, y: bottom }]);
  };
  const duplicateDashboard = () => {
    if (!current) return;
    create.mutate(
      { ...toInput(current), name: uniqueName(`${current.name} (${tr("p.monitor.dash2_copy")})`, list), is_default: false },
      { onError: onErr, onSuccess: (d) => go({ id: (d as MonDashboard).id, t: null, values: {} }) },
    );
  };
  const exportDashboard = () => {
    if (!current) return;
    const blob = new Blob([JSON.stringify(toInput(current), null, 2)], { type: "application/json" });
    const a = document.createElement("a");
    a.href = URL.createObjectURL(blob);
    a.download = `${current.name.replace(/[^\p{L}\p{N}_-]+/gu, "-")}.json`;
    a.click();
    URL.revokeObjectURL(a.href);
  };
  const share = async () => {
    if (!current) return;
    const url = `${location.origin}${viewURL(path, current.id, window, values, false)}`;
    try {
      await navigator.clipboard.writeText(url);
      toast(tr("p.monitor.dash2_link_copied"), "success");
    } catch {
      toast(url, "info");
    }
  };

  const titleOf = (w: MonWidget, vals: VarValues) =>
    (w.title || tr(`p.monitor.widget_${w.type}`)).replace(/\$([a-z][a-z0-9_]*)/g, (m, name: string) => {
      const v = vars.find((x) => x.name === name);
      const chosen = vals[name];
      if (!v || !chosen?.length) return m;
      if (chosen.includes(ALL)) return tr("p.monitor.dash2_all");
      const opts = options(v);
      return chosen.map((c) => opts.find((o) => o.value === c)?.label ?? c).join(", ");
    });

  // A repeated panel shows one part per chosen value of its variable.
  const parts = (w: MonWidget): VarValues[] => {
    const name = w.config.repeat;
    const v = name ? vars.find((x) => x.name === name) : undefined;
    if (!v) return [values];
    const chosen = values[v.name] ?? [];
    const each = chosen.includes(ALL) ? options(v).map((o) => o.value) : chosen;
    return each.slice(0, 12).map((x) => ({ ...values, [v.name]: [x] }));
  };

  const timeLabel =
    "rel" in window
      ? tr("p.monitor.dash2_last", { range: window.rel })
      : `${new Date(window.from).toLocaleString(fmtLocale())} – ${new Date(window.to).toLocaleString(fmtLocale())}`;

  const toolbar = current && (
    <div className="flex flex-wrap items-center gap-2">
      <VariableBar vars={vars} values={values} options={options} onChange={(vals) => go({ values: vals })} />
      <div className="ml-auto flex flex-wrap items-center gap-2">
        <Select
          aria-label={tr("p.monitor.dash2_range")}
          value={"rel" in window ? window.rel : "abs"}
          onChange={(e) => go({ t: { rel: e.target.value } })}
        >
          {!("rel" in window) && <option value="abs">{timeLabel}</option>}
          {timeRanges.map((r) => (
            <option key={r} value={r}>
              {tr("p.monitor.dash2_last", { range: r })}
            </option>
          ))}
        </Select>
        <Button variant="ghost" aria-label={tr("p.monitor.dash2_zoom_out")} title={tr("p.monitor.dash2_zoom_out")} onClick={() => go({ t: zoomOut(window, now) })}>
          −
        </Button>
        <Button variant="ghost" aria-label={tr("p.monitor.dash2_refresh_now")} title={tr("p.monitor.dash2_refresh_now")} onClick={() => setNow(Date.now())}>
          ↻
        </Button>
        <Button variant="ghost" onClick={share}>
          {tr("p.monitor.dash2_share")}
        </Button>
        <Button variant="ghost" onClick={() => go({ kiosk: !kiosk })}>
          {kiosk ? tr("p.monitor.dash2_kiosk_off") : tr("p.monitor.dash2_kiosk")}
        </Button>
      </div>
    </div>
  );

  const grid = current &&
    (current.widgets.length === 0 ? (
      <Card>
        <Empty>{tr("p.monitor.dash_empty")}</Empty>
      </Card>
    ) : (
      <Grid
        boxes={boxes}
        editing={editing && !kiosk}
        onChange={(bs) => setWidgets(withBoxes(current.widgets, bs))}
        render={(id, size) => {
          const w = current.widgets.find((x) => x.id === id);
          if (!w) return null;
          const ps = isQueryPanel(w.type) ? parts(w) : [values];
          return (
            <div className="flex h-full flex-col rounded-lg border border-slate-200 bg-white p-3 dark:border-slate-700 dark:bg-slate-900">
              <div data-drag-handle className={`mb-1 flex items-center justify-between gap-2 ${size.dragHandle}`}>
                <h2 className="truncate text-sm font-semibold">{titleOf(w, values)}</h2>
                {editing && !kiosk && (
                  <div className="flex shrink-0 gap-1">
                    <Button variant="ghost" onClick={() => setPanel(w)}>
                      {tr("common.bewerken")}
                    </Button>
                    <Button variant="ghost" onClick={() => duplicatePanel(w)}>
                      {tr("p.monitor.dash2_duplicate")}
                    </Button>
                    <Button variant="ghost" onClick={() => setWidgets(current.widgets.filter((x) => x.id !== w.id))}>
                      {tr("common.verwijderen")}
                    </Button>
                  </div>
                )}
              </div>
              <div className="min-h-0 flex-1 overflow-hidden">
                {isQueryPanel(w.type) ? (
                  <div className="flex h-full gap-3">
                    {ps.map((vals, i) => (
                      <div key={i} className="flex min-w-0 flex-1 flex-col">
                        {ps.length > 1 && <div className="truncate text-xs text-slate-500">{titleOf({ ...w, title: `$${w.config.repeat}` }, vals)}</div>}
                        <div className="min-h-0 flex-1">
                          <QueryPanel
                            w={ps.length > 1 ? { ...w, w: Math.max(1, Math.round(w.w / ps.length)) } : w}
                            ctx={vals === values ? ctx : { ...ctx, values: vals }}
                            height={size.height - 48 - (ps.length > 1 ? 16 : 0)}
                          />
                        </div>
                      </div>
                    ))}
                  </div>
                ) : (
                  <div className="h-full overflow-auto">
                    <WidgetBody w={w} />
                  </div>
                )}
              </div>
            </div>
          );
        }}
      />
    ));

  if (kiosk && current) {
    return (
      <div className="fixed inset-0 z-40 space-y-3 overflow-auto bg-slate-50 p-4 dark:bg-slate-950">
        <div className="flex items-center gap-3">
          <h1 className="text-lg font-semibold">{current.name}</h1>
          <span className="text-sm text-slate-500">{timeLabel}</span>
        </div>
        {toolbar}
        {grid}
      </div>
    );
  }

  return (
    <div className="space-y-4">
      <PageHeader
        title={tr("p.monitor.dash_title")}
        description={tr("p.monitor.dash_desc")}
        actions={
          admin && (
            <div className="flex gap-2">
              {current && (
                <Button variant={editing ? "primary" : "secondary"} onClick={() => setEditing(!editing)}>
                  {editing ? tr("p.monitor.dash_done") : tr("common.bewerken")}
                </Button>
              )}
              <Button variant="secondary" onClick={() => setImporting(true)}>
                {tr("p.monitor.dash2_import")}
              </Button>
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
                  onClick={() => go({ id: d.id, t: null, values: {} })}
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
                {current.description && <p className="text-sm text-slate-600 dark:text-slate-300">{current.description}</p>}
                {toolbar}
                {editing && (
                  <div className="flex flex-wrap gap-2">
                    <Button onClick={() => setAdding(true)}>{tr("p.monitor.dash_add_widget")}</Button>
                    <Button variant="secondary" onClick={() => setVarsOpen(true)}>
                      {tr("p.monitor.dash2_variables")}
                    </Button>
                    <Button variant="secondary" onClick={() => setSettingsOpen(true)}>
                      {tr("p.monitor.dash2_settings")}
                    </Button>
                    <Button variant="secondary" onClick={duplicateDashboard}>
                      {tr("p.monitor.dash2_duplicate")}
                    </Button>
                    <Button variant="secondary" onClick={exportDashboard}>
                      {tr("p.monitor.dash2_export")}
                    </Button>
                    {!current.is_default && (
                      <Button variant="secondary" onClick={() => update({ ...current, is_default: true })}>
                        {tr("p.monitor.dash_make_default")}
                      </Button>
                    )}
                    <Button
                      variant="ghost"
                      onClick={async () => {
                        if (!(await askConfirm(tr("p.monitor.dash_confirm_delete", { name: current.name }), { danger: true }))) return;
                        del.mutate(current.id, {
                          onError: onErr,
                          onSuccess: () => {
                            setEditing(false);
                            router.replace(path);
                          },
                        });
                      }}
                    >
                      {tr("p.monitor.dash_delete")}
                    </Button>
                  </div>
                )}
                {grid}
              </>
            )}
          </>
        )}
      </QueryState>
      {creating && <NewDashboard onClose={() => setCreating(false)} onMade={(id) => go({ id, t: null, values: {} })} />}
      {importing && (
        <ImportDashboard
          list={list}
          onClose={() => setImporting(false)}
          onImport={(d) =>
            create.mutate(d, {
              onError: onErr,
              onSuccess: (made) => {
                setImporting(false);
                go({ id: (made as MonDashboard).id, t: null, values: {} });
              },
            })
          }
        />
      )}
      {adding && (
        <AddPanel
          onClose={() => setAdding(false)}
          onPick={(type) => {
            setAdding(false);
            const w: MonWidget = { id: newID(), type, title: "", w: isQueryPanel(type) ? 6 : 4, h: isQueryPanel(type) && type !== "stat" ? 8 : 6, config: {} };
            setPanel(w);
          }}
        />
      )}
      {panel && current && isQueryPanel(panel.type) && <PanelEditor widget={panel} vars={vars} onClose={() => setPanel(null)} onSave={savePanel} />}
      {panel && current && !isQueryPanel(panel.type) && (
        <WidgetModal widget={current.widgets.some((x) => x.id === panel.id) ? panel : { ...panel, h: 6 }} onClose={() => setPanel(null)} onSave={savePanel} />
      )}
      {varsOpen && current && (
        <VariablesEditor
          vars={vars}
          onClose={() => setVarsOpen(false)}
          onSave={(variables) => {
            update({ ...current, variables });
            setVarsOpen(false);
          }}
        />
      )}
      {settingsOpen && current && (
        <SettingsDialog
          d={current}
          onClose={() => setSettingsOpen(false)}
          onSave={(d) => {
            update(d);
            setSettingsOpen(false);
          }}
        />
      )}
    </div>
  );
}

function uniqueName(name: string, list: MonDashboard[]): string {
  let n = name;
  for (let i = 2; list.some((d) => d.name === n); i++) n = `${name} ${i}`;
  return n;
}

function AddPanel({ onClose, onPick }: { onClose: () => void; onPick: (t: MonWidget["type"]) => void }) {
  return (
    <Modal title={tr("p.monitor.dash_add_widget")} onClose={onClose}>
      <div className="grid gap-2 sm:grid-cols-2">
        {[...queryTypes, ...legacyTypes].map((t) => (
          <button
            key={t}
            type="button"
            onClick={() => onPick(t)}
            className="rounded border border-slate-200 p-3 text-left hover:border-blue-500 hover:bg-blue-50 dark:border-slate-700 dark:hover:bg-slate-800"
          >
            <div className="font-medium">{tr(`p.monitor.widget_${t}`)}</div>
            <div className="text-xs text-slate-500">{tr(`p.monitor.dash2_about_${t}`)}</div>
          </button>
        ))}
      </div>
    </Modal>
  );
}

function SettingsDialog({ d, onClose, onSave }: { d: MonDashboard; onClose: () => void; onSave: (d: MonDashboard) => void }) {
  const [name, setName] = useState(d.name);
  const [description, setDescription] = useState(d.description ?? "");
  const [range, setRange] = useState<MonDashTimeRange>(d.time_range ?? "6h");
  const [refresh, setRefresh] = useState<MonDashRefresh>(d.refresh ?? "1m");
  const submit = (e: FormEvent) => {
    e.preventDefault();
    onSave({ ...d, name: name.trim(), description, time_range: range, refresh });
  };
  return (
    <Modal title={tr("p.monitor.dash2_settings")} onClose={onClose}>
      <form onSubmit={submit} className="space-y-3">
        <Field label={tr("p.monitor.dash_name")} htmlFor="ds-name">
          <Input id="ds-name" value={name} onChange={(e) => setName(e.target.value)} required maxLength={100} />
        </Field>
        <Field label={tr("p.monitor.dash_description")} htmlFor="ds-desc">
          <Textarea id="ds-desc" value={description} onChange={(e) => setDescription(e.target.value)} rows={2} />
        </Field>
        <Field label={tr("p.monitor.dash2_default_range")} htmlFor="ds-range">
          <Select id="ds-range" value={range} onChange={(e) => setRange(e.target.value as MonDashTimeRange)}>
            {timeRanges.map((r) => (
              <option key={r} value={r}>
                {tr("p.monitor.dash2_last", { range: r })}
              </option>
            ))}
          </Select>
        </Field>
        <Field label={tr("p.monitor.dash2_refresh")} htmlFor="ds-refresh">
          <Select id="ds-refresh" value={refresh} onChange={(e) => setRefresh(e.target.value as MonDashRefresh)}>
            {refreshes.map((r) => (
              <option key={r} value={r}>
                {r === "off" ? tr("p.monitor.dash2_refresh_off") : r}
              </option>
            ))}
          </Select>
        </Field>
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

function ImportDashboard({
  list,
  onClose,
  onImport,
}: {
  list: MonDashboard[];
  onClose: () => void;
  onImport: (d: MonDashboardInput) => void;
}) {
  const [text, setText] = useState("");
  const [err, setErr] = useState("");
  const submit = (e: FormEvent) => {
    e.preventDefault();
    try {
      const d = JSON.parse(text) as MonDashboardInput;
      if (!d || typeof d.name !== "string" || !Array.isArray(d.widgets)) throw new Error("shape");
      onImport({ ...d, name: uniqueName(d.name, list), is_default: false });
    } catch {
      setErr(tr("p.monitor.dash2_import_bad"));
    }
  };
  return (
    <Modal title={tr("p.monitor.dash2_import")} onClose={onClose}>
      <form onSubmit={submit} className="space-y-3">
        <p className="text-sm text-slate-600 dark:text-slate-300">{tr("p.monitor.dash2_import_intro")}</p>
        <input
          type="file"
          accept="application/json,.json"
          className="text-sm"
          onChange={async (e) => {
            const f = e.target.files?.[0];
            if (f) setText(await f.text());
          }}
        />
        <Textarea value={text} onChange={(e) => setText(e.target.value)} rows={10} className="font-mono text-xs" />
        {err && <Alert>{err}</Alert>}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}
          </Button>
          <Button type="submit" disabled={!text.trim()}>
            {tr("p.monitor.dash2_import")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
