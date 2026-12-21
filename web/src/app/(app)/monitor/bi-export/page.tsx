"use client";

import Link from "next/link";
import { useState, type FormEvent } from "react";
import { askConfirm } from "@/components/Confirm";
import { Empty, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Modal } from "@/components/Modal";
import { toast } from "@/components/Toast";
import { Alert, Badge, Button, Card, Field, Input, PageHeader, Select } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import { type MonBIExport, type MonBIExportInput, monApi, useMonBIExports, useMonMutation } from "@/lib/monitor";
import { fmtLocale, tr } from "@/lib/tr";

// BI export: the read-only OData feed for Power BI and Excel, and exports
// of the same tables as CSV or Parquet files on a schedule. Follows
// internal/monitor/bi.go and biexport.go.

const tables: MonBIExportInput["table"][] = ["Hosts", "Items", "Problems", "HourlyTrends", "DailyTrends"];
const formats: MonBIExportInput["format"][] = ["csv", "parquet"];
const schedules: MonBIExportInput["schedule"][] = ["hourly", "daily", "weekly"];

const when = (s?: string | null) => (s ? new Date(s).toLocaleString(fmtLocale()) : "–");

function size(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toLocaleString(fmtLocale(), { maximumFractionDigits: 1 })} KB`;
  return `${(n / 1024 / 1024).toLocaleString(fmtLocale(), { maximumFractionDigits: 1 })} MB`;
}

async function copy(text: string) {
  try {
    await navigator.clipboard.writeText(text);
    toast(tr("p.monitor.bi_copied"), "success");
  } catch {
    toast(text, "info");
  }
}

export default function MonitorBIExportPage() {
  const admin = useIsAdmin();
  const q = useMonBIExports();
  const [edit, setEdit] = useState<MonBIExport | "new" | null>(null);
  const run = useMonMutation((id: string) => monApi.runBIExport(id));
  const del = useMonMutation((id: string) => monApi.deleteBIExport(id));
  const origin = typeof window === "undefined" ? "" : window.location.origin;
  const feed = `${origin}/api/v1/monitor/odata/`;
  return (
    <div className="space-y-6">
      <PageHeader title={tr("p.monitor.bi_title")} description={tr("p.monitor.bi_desc")} />
      <Card>
        <h2 className="mb-2 font-semibold">{tr("p.monitor.bi_feed_title")}</h2>
        <p className="mb-3 text-sm text-slate-600 dark:text-slate-300">{tr("p.monitor.bi_feed_intro")}</p>
        <div className="flex flex-wrap items-center gap-2">
          <code className="rounded bg-slate-100 px-2 py-1 text-sm dark:bg-slate-800">{feed}</code>
          <Button variant="secondary" onClick={() => copy(feed)}>
            {tr("p.monitor.bi_copy")}
          </Button>
          <Link href="/instellingen#dashboard-api" className="text-sm text-blue-600 hover:underline dark:text-blue-400">
            {tr("p.monitor.bi_make_token")}
          </Link>
        </div>
        <ol className="mt-3 list-decimal space-y-1 pl-5 text-sm text-slate-600 dark:text-slate-300">
          <li>{tr("p.monitor.bi_step_token")}</li>
          <li>{tr("p.monitor.bi_step_connect")}</li>
          <li>{tr("p.monitor.bi_step_tables")}</li>
        </ol>
      </Card>

      <Card>
        <div className="mb-3 flex items-center justify-between gap-2">
          <div>
            <h2 className="font-semibold">{tr("p.monitor.bi_exports_title")}</h2>
            <p className="text-sm text-slate-600 dark:text-slate-300">{tr("p.monitor.bi_exports_intro")}</p>
          </div>
          {admin && <Button onClick={() => setEdit("new")}>{tr("p.monitor.bi_add")}</Button>}
        </div>
        {!admin ? (
          <Empty>{tr("p.monitor.bi_admin_only")}</Empty>
        ) : (
          <QueryState q={q}>
            {(q.data ?? []).length === 0 ? (
              <Empty>{tr("p.monitor.bi_none")}</Empty>
            ) : (
              <div className="overflow-x-auto">
                <table className={tableClass}>
                  <thead>
                    <tr>
                      <th className={thClass}>{tr("p.monitor.bi_name")}</th>
                      <th className={thClass}>{tr("p.monitor.bi_table")}</th>
                      <th className={thClass}>{tr("p.monitor.bi_schedule")}</th>
                      <th className={thClass}>{tr("p.monitor.bi_last_run")}</th>
                      <th className={thClass}>{tr("p.monitor.bi_files")}</th>
                      <th className={thClass} />
                    </tr>
                  </thead>
                  <tbody>
                    {(q.data ?? []).map((e) => (
                      <tr key={e.id} className="align-top">
                        <td className={tdClass}>
                          <div className="font-medium">{e.name}</div>
                          {e.filter && <code className="text-xs text-slate-500">{e.filter}</code>}
                          {!e.enabled && (
                            <div>
                              <Badge>{tr("p.monitor.bi_disabled")}</Badge>
                            </div>
                          )}
                        </td>
                        <td className={tdClass}>
                          {tr(`p.monitor.bi_table_${e.table}`)} · {e.format.toUpperCase()}
                        </td>
                        <td className={tdClass}>
                          <div>{tr(`p.monitor.bi_schedule_${e.schedule}`)}</div>
                          <div className="text-xs text-slate-500">
                            {tr("p.monitor.bi_next", { when: e.enabled ? when(e.next_run_at) : "–" })}
                          </div>
                        </td>
                        <td className={tdClass}>
                          {when(e.last_run_at)}
                          {e.last_error && (
                            <div className="mt-1">
                              <Badge tone="red">{tr("p.monitor.bi_failed")}</Badge>
                              <div className="text-xs text-red-700 dark:text-red-300">{e.last_error}</div>
                            </div>
                          )}
                        </td>
                        <td className={tdClass}>
                          {e.files.length === 0 ? (
                            <span className="text-slate-500">–</span>
                          ) : (
                            <ul className="space-y-0.5">
                              {e.files.slice(0, 3).map((f) => (
                                <li key={f.id}>
                                  <a
                                    href={`/api/v1/monitor/bi-exports/${e.id}/files/${f.id}`}
                                    download={f.name}
                                    className="text-blue-600 hover:underline dark:text-blue-400"
                                  >
                                    {f.name}
                                  </a>{" "}
                                  <span className="text-xs text-slate-500">
                                    {tr("p.monitor.bi_rows", { n: f.rows.toLocaleString(fmtLocale()) })} · {size(f.size)}
                                  </span>
                                </li>
                              ))}
                              {e.files.length > 3 && (
                                <li className="text-xs text-slate-500">{tr("p.monitor.bi_more_files", { n: e.files.length - 3 })}</li>
                              )}
                            </ul>
                          )}
                        </td>
                        <td className={`${tdClass} whitespace-nowrap`}>
                          <div className="flex flex-wrap justify-end gap-1">
                            <Button
                              variant="ghost"
                              disabled={run.isPending}
                              onClick={() =>
                                run.mutate(e.id, {
                                  onSuccess: (r) => {
                                    const x = r as MonBIExport;
                                    if (x.last_error) toast(x.last_error, "error");
                                    else toast(tr("p.monitor.bi_run_done"), "success");
                                  },
                                  onError: (err) => toast(err.message, "error"),
                                })
                              }
                            >
                              {tr("p.monitor.bi_run")}
                            </Button>
                            <Button variant="ghost" onClick={() => copy(`${origin}/api/v1/monitor/bi-files/${e.id}`)}>
                              {tr("p.monitor.bi_copy_link")}
                            </Button>
                            <Button variant="ghost" onClick={() => setEdit(e)}>
                              {tr("common.bewerken")}
                            </Button>
                            <Button
                              variant="ghost"
                              onClick={async () => {
                                if (!(await askConfirm(tr("p.monitor.bi_confirm_delete", { name: e.name }), { danger: true }))) return;
                                del.mutate(e.id, { onError: (err) => toast(err.message, "error") });
                              }}
                            >
                              {tr("common.verwijderen")}
                            </Button>
                          </div>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </QueryState>
        )}
      </Card>
      {edit && <ExportModal export={edit === "new" ? null : edit} onClose={() => setEdit(null)} />}
    </div>
  );
}

function ExportModal({ export: e, onClose }: { export: MonBIExport | null; onClose: () => void }) {
  const [v, setV] = useState<MonBIExportInput>(
    e
      ? { name: e.name, table: e.table, format: e.format, schedule: e.schedule, filter: e.filter, keep: e.keep, enabled: e.enabled }
      : { name: "", table: "Problems", format: "csv", schedule: "daily", filter: "", keep: 14, enabled: true },
  );
  const save = useMonMutation((b: MonBIExportInput) => (e ? monApi.updateBIExport(e.id, b) : monApi.createBIExport(b)));
  const set = (p: Partial<MonBIExportInput>) => setV({ ...v, ...p });
  const trend = v.table === "HourlyTrends" || v.table === "DailyTrends";
  const submit = (ev: FormEvent) => {
    ev.preventDefault();
    save.mutate(v, { onSuccess: onClose });
  };
  return (
    <Modal title={e ? tr("p.monitor.bi_edit") : tr("p.monitor.bi_add")} onClose={onClose}>
      <form onSubmit={submit} className="space-y-3">
        <Field label={tr("p.monitor.bi_name")} htmlFor="bi-name">
          <Input id="bi-name" value={v.name} required maxLength={100} onChange={(x) => set({ name: x.target.value })} />
        </Field>
        <div className="grid gap-3 sm:grid-cols-3">
          <Field label={tr("p.monitor.bi_table")} htmlFor="bi-table">
            <Select id="bi-table" value={v.table} onChange={(x) => set({ table: x.target.value as MonBIExportInput["table"] })}>
              {tables.map((t) => (
                <option key={t} value={t}>
                  {tr(`p.monitor.bi_table_${t}`)}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={tr("p.monitor.bi_format")} htmlFor="bi-format">
            <Select id="bi-format" value={v.format} onChange={(x) => set({ format: x.target.value as MonBIExportInput["format"] })}>
              {formats.map((f) => (
                <option key={f} value={f}>
                  {f.toUpperCase()}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={tr("p.monitor.bi_schedule")} htmlFor="bi-schedule">
            <Select id="bi-schedule" value={v.schedule} onChange={(x) => set({ schedule: x.target.value as MonBIExportInput["schedule"] })}>
              {schedules.map((s) => (
                <option key={s} value={s}>
                  {tr(`p.monitor.bi_schedule_${s}`)}
                </option>
              ))}
            </Select>
          </Field>
        </div>
        <p className="text-sm text-slate-600 dark:text-slate-300">{trend ? tr("p.monitor.bi_trend_period") : tr("p.monitor.bi_snapshot")}</p>
        <Field label={tr("p.monitor.bi_filter")} htmlFor="bi-filter" hint={tr("p.monitor.bi_filter_hint")}>
          <Input id="bi-filter" value={v.filter ?? ""} maxLength={2000} onChange={(x) => set({ filter: x.target.value })} className="font-mono" />
        </Field>
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={tr("p.monitor.bi_keep")} htmlFor="bi-keep">
            <Input id="bi-keep" type="number" min={1} max={100} value={v.keep ?? 14} onChange={(x) => set({ keep: Number(x.target.value) })} />
          </Field>
          <label className="flex items-center gap-2 self-end pb-2 text-sm">
            <input type="checkbox" checked={!!v.enabled} onChange={(x) => set({ enabled: x.target.checked })} />
            {tr("p.monitor.bi_enabled")}
          </label>
        </div>
        {save.error && <Alert>{save.error.message}</Alert>}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}
          </Button>
          <Button type="submit" disabled={save.isPending}>
            {tr("common.opslaan")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
