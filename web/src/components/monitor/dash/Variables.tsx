"use client";

import { useState, type FormEvent } from "react";
import { Modal } from "@/components/Modal";
import { Alert, Button, Field, Input, Select } from "@/components/ui";
import { ALL, type Option, type VarValues } from "@/lib/dashboards";
import type { MonVariable } from "@/lib/monitor";
import { tr } from "@/lib/tr";

// Variables of a dashboard: the bar above the panels picks their values,
// the editor defines them (host, cluster, tag value or a custom list).

export function VariableBar({
  vars,
  values,
  options,
  onChange,
}: {
  vars: MonVariable[];
  values: VarValues;
  options: (v: MonVariable) => Option[];
  onChange: (values: VarValues) => void;
}) {
  if (vars.length === 0) return null;
  return (
    <div className="flex flex-wrap items-center gap-3">
      {vars.map((v) => {
        const opts = options(v);
        const chosen = values[v.name] ?? [];
        const set = (vs: string[]) => onChange({ ...values, [v.name]: vs });
        const id = `var-${v.name}`;
        return (
          <label key={v.name} htmlFor={id} className="flex items-center gap-2 text-sm">
            <span className="font-medium text-slate-600 dark:text-slate-300">{v.label || v.name}</span>
            {v.multi ? (
              <select
                id={id}
                multiple
                size={Math.min(4, opts.length + (v.include_all ? 1 : 0))}
                value={chosen}
                onChange={(e) => {
                  const picked = [...e.target.selectedOptions].map((o) => o.value);
                  // Picking "all" next to single values means all.
                  set(picked.includes(ALL) && !chosen.includes(ALL) ? [ALL] : picked.filter((x) => x !== ALL || picked.length === 1));
                }}
                className="min-w-[10rem] rounded-md border border-slate-300 bg-white px-2 py-1 text-sm dark:border-slate-600 dark:bg-slate-900"
              >
                {v.include_all && <option value={ALL}>{tr("p.monitor.dash2_all")}</option>}
                {opts.map((o) => (
                  <option key={o.value} value={o.value}>
                    {o.label}
                  </option>
                ))}
              </select>
            ) : (
              <Select id={id} value={chosen[0] ?? ""} onChange={(e) => set([e.target.value])}>
                {v.include_all && <option value={ALL}>{tr("p.monitor.dash2_all")}</option>}
                {opts.map((o) => (
                  <option key={o.value} value={o.value}>
                    {o.label}
                  </option>
                ))}
              </Select>
            )}
          </label>
        );
      })}
    </div>
  );
}

const types: MonVariable["type"][] = ["host", "cluster", "tag", "custom"];
const nameRe = /^[a-z][a-z0-9_]{0,30}$/;

export function VariablesEditor({
  vars,
  onClose,
  onSave,
}: {
  vars: MonVariable[];
  onClose: () => void;
  onSave: (vars: MonVariable[]) => void;
}) {
  const [list, setList] = useState<MonVariable[]>(() => vars.map((v) => ({ ...v })));
  const [err, setErr] = useState("");
  const set = (i: number, p: Partial<MonVariable>) => setList(list.map((v, j) => (j === i ? { ...v, ...p } : v)));
  const submit = (e: FormEvent) => {
    e.preventDefault();
    const names = new Set<string>();
    for (const v of list) {
      if (!nameRe.test(v.name) || names.has(v.name)) {
        setErr(tr("p.monitor.dash2_var_bad_name", { name: v.name }));
        return;
      }
      names.add(v.name);
    }
    onSave(list);
  };
  return (
    <Modal title={tr("p.monitor.dash2_variables")} onClose={onClose}>
      <form onSubmit={submit} className="space-y-4">
        <p className="text-sm text-slate-600 dark:text-slate-300">{tr("p.monitor.dash2_var_intro")}</p>
        {list.map((v, i) => (
          <fieldset key={i} className="space-y-2 rounded border border-slate-200 p-3 dark:border-slate-700">
            <div className="grid gap-2 sm:grid-cols-3">
              <Field label={tr("p.monitor.dash2_var_name")} htmlFor={`vn-${i}`}>
                <Input id={`vn-${i}`} value={v.name} required maxLength={32} onChange={(e) => set(i, { name: e.target.value.toLowerCase() })} />
              </Field>
              <Field label={tr("p.monitor.dash2_label")} htmlFor={`vl-${i}`}>
                <Input id={`vl-${i}`} value={v.label ?? ""} maxLength={64} onChange={(e) => set(i, { label: e.target.value })} />
              </Field>
              <Field label={tr("p.monitor.dash2_var_type")} htmlFor={`vt-${i}`}>
                <Select id={`vt-${i}`} value={v.type} onChange={(e) => set(i, { type: e.target.value as MonVariable["type"] })}>
                  {types.map((t) => (
                    <option key={t} value={t}>
                      {tr(`p.monitor.dash2_var_type_${t}`)}
                    </option>
                  ))}
                </Select>
              </Field>
            </div>
            {v.type === "tag" && (
              <Field label={tr("p.monitor.dash2_var_tag")} htmlFor={`vg-${i}`}>
                <Input id={`vg-${i}`} value={v.tag ?? ""} required maxLength={64} onChange={(e) => set(i, { tag: e.target.value })} />
              </Field>
            )}
            {v.type === "custom" && (
              <Field label={tr("p.monitor.dash2_var_options")} htmlFor={`vo-${i}`}>
                <Input
                  id={`vo-${i}`}
                  value={(v.options ?? []).join(", ")}
                  onChange={(e) => set(i, { options: e.target.value.split(",").map((x) => x.trim()).filter(Boolean) })}
                />
              </Field>
            )}
            <Field label={tr("p.monitor.dash2_var_default")} htmlFor={`vd-${i}`}>
              <Input
                id={`vd-${i}`}
                value={(v.default ?? []).join(", ")}
                onChange={(e) => set(i, { default: e.target.value.split(",").map((x) => x.trim()).filter(Boolean) })}
              />
            </Field>
            <div className="flex flex-wrap items-center gap-4 text-sm">
              <label className="flex items-center gap-2">
                <input type="checkbox" checked={!!v.multi} onChange={(e) => set(i, { multi: e.target.checked })} />
                {tr("p.monitor.dash2_var_multi")}
              </label>
              <label className="flex items-center gap-2">
                <input type="checkbox" checked={!!v.include_all} onChange={(e) => set(i, { include_all: e.target.checked })} />
                {tr("p.monitor.dash2_var_include_all")}
              </label>
              <Button type="button" variant="ghost" className="ml-auto" onClick={() => setList(list.filter((_, j) => j !== i))}>
                {tr("common.verwijderen")}
              </Button>
            </div>
          </fieldset>
        ))}
        {list.length < 10 && (
          <Button type="button" variant="secondary" onClick={() => setList([...list, { name: `var${list.length + 1}`, type: "host", include_all: true }])}>
            {tr("p.monitor.dash2_var_add")}
          </Button>
        )}
        {err && <Alert>{err}</Alert>}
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
