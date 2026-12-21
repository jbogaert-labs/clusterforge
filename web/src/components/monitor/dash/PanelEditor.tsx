"use client";

import { useState, type FormEvent } from "react";
import { Modal } from "@/components/Modal";
import { Button, Field, Input, Select } from "@/components/ui";
import { palette } from "@/lib/dashboards";
import { useClusters } from "@/lib/inventory";
import {
  useMonHosts,
  useMonValues,
  type MonPanelQuery,
  type MonThreshold,
  type MonVariable,
  type MonWidget,
} from "@/lib/monitor";
import { tr } from "@/lib/tr";

// PanelEditor sets up a panel that reads series: its queries (which hosts,
// which item key, with * for several), how it looks (lines, areas, bars,
// stacked; reduction for stat, gauge, bar gauge, table and pie), the
// thresholds that colour it and whether it repeats per variable value.

type Kind = "timeseries" | "stat" | "gauge" | "bargauge" | "table" | "pie";

const kinds: Kind[] = ["timeseries", "stat", "gauge", "bargauge", "table", "pie"];

type HostMode = "var" | "hosts" | "cluster" | "tag" | "all";

function hostMode(q: MonPanelQuery): HostMode {
  if (q.host_var) return "var";
  if (q.host_ids?.length) return "hosts";
  if (q.cluster_id) return "cluster";
  if (q.tag) return "tag";
  return "all";
}

const refs = "ABCDEFGHIJ";

export function PanelEditor({
  widget,
  vars,
  onClose,
  onSave,
}: {
  widget: MonWidget;
  vars: MonVariable[];
  onClose: () => void;
  onSave: (w: MonWidget) => void;
}) {
  const [w, setW] = useState<MonWidget>(() => ({
    ...widget,
    config: { ...widget.config, queries: widget.config.queries?.length ? widget.config.queries : [{ ref: "A", key: "", host_var: vars.find((v) => v.type !== "custom")?.name }] },
  }));
  const conf = (p: Partial<MonWidget["config"]>) => setW({ ...w, config: { ...w.config, ...p } });
  const qs = w.config.queries ?? [];
  const setQ = (i: number, p: Partial<MonPanelQuery>) => conf({ queries: qs.map((q, j) => (j === i ? { ...q, ...p } : q)) });
  const ths = w.config.thresholds ?? [];
  const setT = (list: MonThreshold[]) => conf({ thresholds: list });
  const num = (v: string) => (v.trim() === "" ? undefined : Number(v));
  const submit = (e: FormEvent) => {
    e.preventDefault();
    onSave(w);
  };
  const series = w.type === "timeseries";
  return (
    <Modal title={tr("p.monitor.dash_edit_widget")} onClose={onClose} wide>
      <form className="space-y-5" onSubmit={submit}>
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={tr("p.monitor.dash_widget_type")} htmlFor="pe-type">
            <Select id="pe-type" value={w.type} onChange={(e) => setW({ ...w, type: e.target.value as Kind })}>
              {kinds.map((k) => (
                <option key={k} value={k}>
                  {tr(`p.monitor.widget_${k}`)}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={tr("p.monitor.dash_widget_title")} htmlFor="pe-title" hint={tr("p.monitor.dash2_title_hint")}>
            <Input id="pe-title" value={w.title} maxLength={128} onChange={(e) => setW({ ...w, title: e.target.value })} />
          </Field>
        </div>

        <fieldset className="space-y-3">
          <legend className="text-sm font-semibold">{tr("p.monitor.dash2_queries")}</legend>
          {qs.map((q, i) => (
            <QueryRow
              key={i}
              q={q}
              vars={vars}
              onChange={(p) => setQ(i, p)}
              onRemove={qs.length > 1 ? () => conf({ queries: qs.filter((_, j) => j !== i) }) : undefined}
            />
          ))}
          {qs.length < 10 && (
            <Button
              type="button"
              variant="secondary"
              onClick={() => {
                const ref = [...refs].find((r) => !qs.some((q) => q.ref === r)) ?? "J";
                conf({ queries: [...qs, { ref, key: "", host_var: qs[0]?.host_var }] });
              }}
            >
              {tr("p.monitor.dash2_add_query")}
            </Button>
          )}
        </fieldset>

        <fieldset className="grid gap-3 sm:grid-cols-3">
          <legend className="col-span-full text-sm font-semibold">{tr("p.monitor.dash2_display")}</legend>
          {series ? (
            <>
              <Field label={tr("p.monitor.dash2_draw")} htmlFor="pe-draw">
                <Select id="pe-draw" value={w.config.draw ?? "line"} onChange={(e) => conf({ draw: e.target.value as "line" })}>
                  {["line", "area", "bars", "points"].map((d) => (
                    <option key={d} value={d}>
                      {tr(`p.monitor.dash2_draw_${d}`)}
                    </option>
                  ))}
                </Select>
              </Field>
              <Field label={tr("p.monitor.dash2_legend")} htmlFor="pe-legend">
                <Select id="pe-legend" value={w.config.legend ?? "list"} onChange={(e) => conf({ legend: e.target.value as "list" })}>
                  <option value="list">{tr("p.monitor.dash2_legend_list")}</option>
                  <option value="off">{tr("p.monitor.dash2_legend_off")}</option>
                </Select>
              </Field>
              <div className="flex flex-col justify-end gap-1 text-sm">
                <label className="flex items-center gap-2">
                  <input type="checkbox" checked={!!w.config.stack} onChange={(e) => conf({ stack: e.target.checked })} />
                  {tr("p.monitor.dash2_stack")}
                </label>
                <label className="flex items-center gap-2">
                  <input type="checkbox" checked={!!w.config.annotations} onChange={(e) => conf({ annotations: e.target.checked })} />
                  {tr("p.monitor.dash2_annotations")}
                </label>
              </div>
            </>
          ) : (
            <Field label={tr("p.monitor.dash2_reduce")} htmlFor="pe-reduce" hint={tr("p.monitor.dash2_reduce_hint")}>
              <Select id="pe-reduce" value={w.config.reduce ?? "last"} onChange={(e) => conf({ reduce: e.target.value as "last" })}>
                {["last", "avg", "min", "max", "sum"].map((r) => (
                  <option key={r} value={r}>
                    {tr(`p.monitor.dash2_reduce_${r}`)}
                  </option>
                ))}
              </Select>
            </Field>
          )}
          <Field label={tr("p.monitor.dash2_min")} htmlFor="pe-min">
            <Input id="pe-min" type="number" step="any" value={w.config.min ?? ""} onChange={(e) => conf({ min: num(e.target.value) })} />
          </Field>
          <Field label={tr("p.monitor.dash2_max")} htmlFor="pe-max">
            <Input id="pe-max" type="number" step="any" value={w.config.max ?? ""} onChange={(e) => conf({ max: num(e.target.value) })} />
          </Field>
          <Field label={tr("p.monitor.dash2_decimals")} htmlFor="pe-dec">
            <Input id="pe-dec" type="number" min={0} max={6} value={w.config.decimals ?? ""} onChange={(e) => conf({ decimals: num(e.target.value) })} />
          </Field>
          <Field label={tr("p.monitor.dash2_repeat")} htmlFor="pe-repeat" hint={tr("p.monitor.dash2_repeat_hint")}>
            <Select id="pe-repeat" value={w.config.repeat ?? ""} onChange={(e) => conf({ repeat: e.target.value || undefined })}>
              <option value="">{tr("p.monitor.dash2_repeat_none")}</option>
              {vars
                .filter((v) => v.multi)
                .map((v) => (
                  <option key={v.name} value={v.name}>
                    ${v.name}
                  </option>
                ))}
            </Select>
          </Field>
        </fieldset>

        <fieldset className="space-y-2">
          <legend className="text-sm font-semibold">{tr("p.monitor.dash2_thresholds")}</legend>
          <p className="text-xs text-slate-500">{tr("p.monitor.dash2_thresholds_hint")}</p>
          {ths.map((t, i) => (
            <div key={i} className="flex items-center gap-2">
              <Input
                type="number"
                step="any"
                aria-label={tr("p.monitor.dash2_threshold_value")}
                value={t.value}
                onChange={(e) => setT(ths.map((x, j) => (j === i ? { ...x, value: Number(e.target.value) } : x)))}
                className="w-32"
              />
              <input
                type="color"
                aria-label={tr("p.monitor.dash2_threshold_color")}
                value={t.color}
                onChange={(e) => setT(ths.map((x, j) => (j === i ? { ...x, color: e.target.value } : x)))}
              />
              <Button type="button" variant="ghost" onClick={() => setT(ths.filter((_, j) => j !== i))}>
                {tr("common.verwijderen")}
              </Button>
            </div>
          ))}
          {ths.length < 10 && (
            <Button
              type="button"
              variant="secondary"
              onClick={() => setT([...ths, { value: ths.length ? ths[ths.length - 1].value + 10 : 80, color: ths.length ? "#dc2626" : "#d97706" }])}
            >
              {tr("p.monitor.dash2_add_threshold")}
            </Button>
          )}
        </fieldset>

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

function QueryRow({
  q,
  vars,
  onChange,
  onRemove,
}: {
  q: MonPanelQuery;
  vars: MonVariable[];
  onChange: (p: Partial<MonPanelQuery>) => void;
  onRemove?: () => void;
}) {
  const hosts = useMonHosts();
  const clusters = useClusters();
  const mode = hostMode(q);
  // Item keys to choose from: those of a host the query picks.
  const sample = q.host_ids?.[0] ?? hosts.data?.find((h) => !q.cluster_id || h.cluster_id === q.cluster_id)?.id ?? null;
  const values = useMonValues(sample);
  const listID = `pe-keys-${q.ref}`;
  const setMode = (m: HostMode) =>
    onChange({
      host_var: m === "var" ? vars[0]?.name : undefined,
      host_ids: m === "hosts" ? [] : undefined,
      cluster_id: m === "cluster" ? (clusters.data?.[0]?.id ?? undefined) : undefined,
      tag: m === "tag" ? "" : undefined,
    });
  return (
    <div className="space-y-2 rounded-md border border-slate-200 p-3 dark:border-slate-700">
      <div className="flex items-center justify-between">
        <span className="font-mono text-sm font-semibold">{q.ref}</span>
        {onRemove && (
          <Button type="button" variant="ghost" onClick={onRemove}>
            {tr("common.verwijderen")}
          </Button>
        )}
      </div>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("p.monitor.dash2_hosts")} htmlFor={`pe-hm-${q.ref}`}>
          <Select id={`pe-hm-${q.ref}`} value={mode} onChange={(e) => setMode(e.target.value as HostMode)}>
            {vars.length > 0 && <option value="var">{tr("p.monitor.dash2_hosts_var")}</option>}
            <option value="hosts">{tr("p.monitor.dash2_hosts_pick")}</option>
            <option value="cluster">{tr("p.monitor.dash2_hosts_cluster")}</option>
            <option value="tag">{tr("p.monitor.dash2_hosts_tag")}</option>
            <option value="all">{tr("p.monitor.dash2_hosts_all")}</option>
          </Select>
        </Field>
        {mode === "var" && (
          <Field label={tr("p.monitor.dash2_variable")} htmlFor={`pe-var-${q.ref}`}>
            <Select id={`pe-var-${q.ref}`} value={q.host_var ?? ""} onChange={(e) => onChange({ host_var: e.target.value })}>
              {vars.map((v) => (
                <option key={v.name} value={v.name}>
                  ${v.name}
                  {v.label ? ` (${v.label})` : ""}
                </option>
              ))}
            </Select>
          </Field>
        )}
        {mode === "hosts" && (
          <Field label={tr("p.monitor.dash2_hosts_pick")} htmlFor={`pe-h-${q.ref}`}>
            <Select
              id={`pe-h-${q.ref}`}
              multiple
              size={5}
              value={q.host_ids ?? []}
              onChange={(e) => onChange({ host_ids: [...e.target.selectedOptions].map((o) => o.value).slice(0, 50) })}
            >
              {(hosts.data ?? []).map((h) => (
                <option key={h.id} value={h.id}>
                  {h.name}
                </option>
              ))}
            </Select>
          </Field>
        )}
        {mode === "cluster" && (
          <Field label={tr("p.monitor.dash2_hosts_cluster")} htmlFor={`pe-c-${q.ref}`}>
            <Select id={`pe-c-${q.ref}`} value={q.cluster_id ?? ""} onChange={(e) => onChange({ cluster_id: e.target.value })}>
              {(clusters.data ?? []).map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))}
            </Select>
          </Field>
        )}
        {mode === "tag" && (
          <Field label={tr("p.monitor.dash_widget_tag")} htmlFor={`pe-t-${q.ref}`} hint={tr("p.monitor.dash_widget_tag_hint")}>
            <Input id={`pe-t-${q.ref}`} value={q.tag ?? ""} placeholder="hostgroup=web" onChange={(e) => onChange({ tag: e.target.value })} />
          </Field>
        )}
      </div>
      <div className="grid gap-3 sm:grid-cols-[2fr_1fr_1fr_auto]">
        <Field label={tr("p.monitor.dash_widget_item")} htmlFor={`pe-k-${q.ref}`} hint={tr("p.monitor.dash2_key_hint")}>
          <Input id={`pe-k-${q.ref}`} required list={listID} value={q.key} className="font-mono" onChange={(e) => onChange({ key: e.target.value })} />
          <datalist id={listID}>
            {(values.data ?? []).map((v) => (
              <option key={v.key} value={v.key} />
            ))}
          </datalist>
        </Field>
        <Field label={tr("p.monitor.dash2_label")} htmlFor={`pe-l-${q.ref}`} hint={tr("p.monitor.dash2_label_hint")}>
          <Input id={`pe-l-${q.ref}`} value={q.label ?? ""} maxLength={128} onChange={(e) => onChange({ label: e.target.value || undefined })} />
        </Field>
        <Field label={tr("p.monitor.dash2_agg")} htmlFor={`pe-a-${q.ref}`}>
          <Select id={`pe-a-${q.ref}`} value={q.agg ?? "avg"} onChange={(e) => onChange({ agg: e.target.value as "avg" })}>
            <option value="avg">{tr("p.monitor.dash2_reduce_avg")}</option>
            <option value="min">{tr("p.monitor.dash2_reduce_min")}</option>
            <option value="max">{tr("p.monitor.dash2_reduce_max")}</option>
          </Select>
        </Field>
        <Field label={tr("p.monitor.dash2_color")} htmlFor={`pe-col-${q.ref}`}>
          <input
            id={`pe-col-${q.ref}`}
            type="color"
            value={q.color ?? palette[refs.indexOf(q.ref ?? "A") % palette.length]}
            onChange={(e) => onChange({ color: e.target.value })}
            className="h-9 w-12"
          />
        </Field>
      </div>
    </div>
  );
}
