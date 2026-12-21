"use client";

import { useState } from "react";
import { askConfirm } from "@/components/Confirm";
import {
  Empty,
  QueryState,
  tableClass,
  tdClass,
  thClass,
} from "@/components/inventory/bits";
import { Modal } from "@/components/Modal";
import { SeverityBadge } from "@/components/monitor/bits";
import { toast } from "@/components/Toast";
import {
  Badge,
  Button,
  Card,
  Field,
  Input,
  PageHeader,
  Select,
} from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import {
  type MonReport,
  type MonReportInput,
  type MonReportQuery,
  monApi,
  severityLabel,
  useMonAvailabilityReport,
  useMonMutation,
  useMonScheduledReports,
  useMonTopReport,
} from "@/lib/monitor";
import { useNotify } from "@/lib/notify";
import { fmtLocale, tr } from "@/lib/tr";

// Reports: availability per host and the most frequent problems over a
// period, with a CSV download, and reports sent on a schedule through the
// notification channels. Follows internal/monitor/reports.go.

type Tab = "availability" | "top" | "scheduled";

const pct = (n: number) =>
  `${n.toLocaleString(fmtLocale(), { maximumFractionDigits: 3 })} %`;

const dur = (sec: number) => {
  const h = Math.floor(sec / 3600);
  const m = Math.round((sec % 3600) / 60);
  return h > 0 ? `${h} h ${m} min` : `${m} min`;
};

// csv downloads rows as a CSV file.
function csv(name: string, header: string[], rows: (string | number)[][]) {
  const cell = (v: string | number) => {
    const s = String(v);
    return /[",\n;]/.test(s) ? `"${s.replace(/"/g, '""')}"` : s;
  };
  const text = [header, ...rows].map((r) => r.map(cell).join(",")).join("\n");
  const url = URL.createObjectURL(
    new Blob([text + "\n"], { type: "text/csv" }),
  );
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  a.click();
  URL.revokeObjectURL(url);
}

export default function MonitorReportsPage() {
  const [tab, setTab] = useState<Tab>("availability");
  const [query, setQuery] = useState<MonReportQuery>({
    days: 7,
    min_severity: 2,
    tag: "",
  });
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.monitor.rep_title")}
        description={tr("p.monitor.rep_desc")}
      />
      <div className="flex flex-wrap gap-2">
        {(["availability", "top", "scheduled"] as Tab[]).map((t) => (
          <Button
            key={t}
            variant={tab === t ? "primary" : "secondary"}
            onClick={() => setTab(t)}
          >
            {tr(`p.monitor.rep_tab_${t}`)}
          </Button>
        ))}
      </div>
      {tab !== "scheduled" && (
        <Card>
          <div className="grid gap-4 md:grid-cols-3">
            <Field label={tr("p.monitor.rep_period")} htmlFor="rep-days">
              <Select
                id="rep-days"
                value={query.days}
                onChange={(e) =>
                  setQuery({ ...query, days: Number(e.target.value) })
                }
              >
                {[1, 7, 30, 90, 365].map((d) => (
                  <option key={d} value={d}>
                    {tr("p.monitor.svc_days", { n: d })}
                  </option>
                ))}
              </Select>
            </Field>
            <Field label={tr("p.monitor.rep_min_severity")} htmlFor="rep-sev">
              <Select
                id="rep-sev"
                value={query.min_severity}
                onChange={(e) =>
                  setQuery({ ...query, min_severity: Number(e.target.value) })
                }
              >
                {[0, 1, 2, 3, 4, 5].map((n) => (
                  <option key={n} value={n}>
                    {severityLabel(n)}
                  </option>
                ))}
              </Select>
            </Field>
            <Field
              label={tr("p.monitor.rep_tag")}
              htmlFor="rep-tag"
              hint={tr("p.monitor.rep_tag_hint")}
            >
              <Input
                id="rep-tag"
                defaultValue={query.tag}
                onBlur={(e) => setQuery({ ...query, tag: e.target.value })}
              />
            </Field>
          </div>
        </Card>
      )}
      {tab === "availability" && <Availability query={query} />}
      {tab === "top" && <Top query={query} />}
      {tab === "scheduled" && <Scheduled />}
    </div>
  );
}

function Availability({ query }: { query: MonReportQuery }) {
  const q = useMonAvailabilityReport(query);
  const rows = q.data ?? [];
  return (
    <Card>
      <div className="mb-3 flex justify-end">
        <Button
          variant="secondary"
          disabled={rows.length === 0}
          onClick={() =>
            csv(
              `availability-${query.days}d.csv`,
              [
                "host",
                "cluster",
                "availability",
                "problem_seconds",
                "problems",
                "worst_severity",
              ],
              rows.map((r) => [
                r.host,
                r.cluster_name,
                r.availability,
                r.problem_seconds,
                r.problems,
                r.worst_severity,
              ]),
            )
          }
        >
          {tr("p.monitor.rep_csv")}
        </Button>
      </div>
      <QueryState q={q}>
        {rows.length === 0 ? (
          <Empty>{tr("p.monitor.rep_none")}</Empty>
        ) : (
          <div className="overflow-x-auto">
            <table className={tableClass}>
              <thead>
                <tr>
                  <th className={thClass}>{tr("p.monitor.inv_host")}</th>
                  <th className={thClass}>
                    {tr("p.monitor.rep_availability")}
                  </th>
                  <th className={thClass}>{tr("p.monitor.rep_downtime")}</th>
                  <th className={thClass}>{tr("p.monitor.rep_problems")}</th>
                  <th className={thClass}>{tr("p.monitor.rep_worst")}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {rows.map((r) => (
                  <tr key={r.host_id}>
                    <td className={tdClass}>
                      <span className="font-medium">{r.host}</span>
                      {r.cluster_name && (
                        <div className="text-xs text-slate-500">
                          {r.cluster_name}
                        </div>
                      )}
                    </td>
                    <td className={tdClass}>
                      <Badge
                        tone={
                          r.availability >= 99.9
                            ? "green"
                            : r.availability >= 99
                              ? "amber"
                              : "red"
                        }
                      >
                        {pct(r.availability)}
                      </Badge>
                    </td>
                    <td className={tdClass}>{dur(r.problem_seconds)}</td>
                    <td className={tdClass}>{r.problems}</td>
                    <td className={tdClass}>
                      {r.worst_severity >= 0 && (
                        <SeverityBadge severity={r.worst_severity} />
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </QueryState>
    </Card>
  );
}

function Top({ query }: { query: MonReportQuery }) {
  const q = useMonTopReport(query);
  const rows = q.data ?? [];
  return (
    <Card>
      <div className="mb-3 flex justify-end">
        <Button
          variant="secondary"
          disabled={rows.length === 0}
          onClick={() =>
            csv(
              `top-problems-${query.days}d.csv`,
              [
                "problem",
                "count",
                "hosts",
                "total_seconds",
                "worst_severity",
                "acknowledged",
              ],
              rows.map((r) => [
                r.name,
                r.count,
                r.hosts,
                r.total_seconds,
                r.worst_severity,
                r.acked,
              ]),
            )
          }
        >
          {tr("p.monitor.rep_csv")}
        </Button>
      </div>
      <QueryState q={q}>
        {rows.length === 0 ? (
          <Empty>{tr("p.monitor.rep_none")}</Empty>
        ) : (
          <div className="overflow-x-auto">
            <table className={tableClass}>
              <thead>
                <tr>
                  <th className={thClass}>{tr("p.monitor.rep_problem")}</th>
                  <th className={thClass}>{tr("p.monitor.rep_count")}</th>
                  <th className={thClass}>{tr("p.monitor.rep_hosts")}</th>
                  <th className={thClass}>{tr("p.monitor.rep_downtime")}</th>
                  <th className={thClass}>{tr("p.monitor.rep_acked")}</th>
                  <th className={thClass}>{tr("p.monitor.rep_worst")}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {rows.map((r) => (
                  <tr key={r.name}>
                    <td className={`${tdClass} font-medium`}>{r.name}</td>
                    <td className={tdClass}>{r.count}</td>
                    <td className={tdClass}>{r.hosts}</td>
                    <td className={tdClass}>{dur(r.total_seconds)}</td>
                    <td className={tdClass}>{r.acked}</td>
                    <td className={tdClass}>
                      <SeverityBadge severity={r.worst_severity} />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </QueryState>
    </Card>
  );
}

const weekdays = [0, 1, 2, 3, 4, 5, 6];

function Scheduled() {
  const admin = useIsAdmin();
  const q = useMonScheduledReports();
  const [edit, setEdit] = useState<MonReport | "new" | null>(null);
  const del = useMonMutation((id: string) => monApi.deleteReport(id));
  const send = useMonMutation((id: string) => monApi.sendReport(id));
  const onErr = (err: Error) => toast(err.message, "error");
  const list = q.data ?? [];
  return (
    <Card>
      <div className="mb-3 flex items-center justify-between gap-2">
        <p className="text-sm text-slate-500">
          {tr("p.monitor.rep_sched_desc")}
        </p>
        {admin && (
          <Button onClick={() => setEdit("new")}>
            {tr("p.monitor.rep_add")}
          </Button>
        )}
      </div>
      <QueryState q={q}>
        {list.length === 0 ? (
          <Empty>{tr("p.monitor.rep_sched_none")}</Empty>
        ) : (
          <div className="overflow-x-auto">
            <table className={tableClass}>
              <thead>
                <tr>
                  <th className={thClass}>{tr("p.monitor.map_name")}</th>
                  <th className={thClass}>{tr("p.monitor.rep_kind")}</th>
                  <th className={thClass}>{tr("p.monitor.rep_when")}</th>
                  <th className={thClass}>{tr("p.monitor.rep_last")}</th>
                  <th className={thClass} />
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {list.map((r) => (
                  <tr key={r.id}>
                    <td className={tdClass}>
                      <span className="font-medium">{r.name}</span>{" "}
                      {!r.enabled && (
                        <Badge tone="slate">{tr("p.monitor.rep_off")}</Badge>
                      )}
                    </td>
                    <td className={tdClass}>
                      {tr(`p.monitor.rep_kind_${r.kind}`)}
                    </td>
                    <td className={tdClass}>
                      {r.period === "month"
                        ? tr("p.monitor.rep_when_month", { hour: r.hour })
                        : tr("p.monitor.rep_when_week", {
                            day: tr(`p.monitor.rep_day_${r.weekday}`),
                            hour: r.hour,
                          })}
                    </td>
                    <td className={tdClass}>
                      {r.last_sent_at
                        ? new Date(r.last_sent_at).toLocaleString(fmtLocale())
                        : ""}
                    </td>
                    <td className={`${tdClass} text-right`}>
                      {admin && (
                        <div className="flex justify-end gap-1">
                          <Button
                            variant="ghost"
                            onClick={() =>
                              send.mutate(r.id, {
                                onSuccess: () =>
                                  toast(tr("p.monitor.rep_sent"), "success"),
                                onError: onErr,
                              })
                            }
                          >
                            {tr("p.monitor.rep_send")}
                          </Button>
                          <Button variant="ghost" onClick={() => setEdit(r)}>
                            {tr("p.monitor.inv_edit")}
                          </Button>
                          <Button
                            variant="ghost"
                            onClick={async () => {
                              if (
                                await askConfirm(
                                  tr("p.monitor.rep_delete_confirm", {
                                    name: r.name,
                                  }),
                                )
                              )
                                del.mutate(r.id, { onError: onErr });
                            }}
                          >
                            {tr("p.monitor.map_delete")}
                          </Button>
                        </div>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </QueryState>
      {edit && (
        <ReportModal
          report={edit === "new" ? null : edit}
          onClose={() => setEdit(null)}
        />
      )}
    </Card>
  );
}

function ReportModal({
  report,
  onClose,
}: {
  report: MonReport | null;
  onClose: () => void;
}) {
  const notify = useNotify();
  const channels = notify.data?.channels ?? [];
  const [form, setForm] = useState<Required<MonReportInput>>({
    name: report?.name ?? "",
    kind: report?.kind ?? "availability",
    period: report?.period ?? "week",
    weekday: report?.weekday ?? 1,
    hour: report?.hour ?? 8,
    min_severity: report?.min_severity ?? 2,
    host_tags: report?.host_tags ?? [],
    channels: report?.channels ?? [],
    enabled: report?.enabled ?? true,
  });
  const [tags, setTags] = useState(
    (report?.host_tags ?? [])
      .map((t) => (t.value ? `${t.tag}=${t.value}` : t.tag))
      .join("\n"),
  );
  const save = useMonMutation(() => {
    const body: MonReportInput = {
      ...form,
      host_tags: tags
        .split(/[\n,]/)
        .map((l) => l.trim())
        .filter(Boolean)
        .map((l) => {
          const i = l.indexOf("=");
          return i < 0
            ? { tag: l, value: "" }
            : { tag: l.slice(0, i).trim(), value: l.slice(i + 1).trim() };
        }),
    };
    return report
      ? monApi.updateReport(report.id, body)
      : monApi.createReport(body);
  });
  const set = <K extends keyof MonReportInput>(k: K, v: MonReportInput[K]) =>
    setForm({ ...form, [k]: v });
  return (
    <Modal
      title={report ? report.name : tr("p.monitor.rep_add")}
      onClose={onClose}
    >
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault();
          save.mutate(undefined, {
            onSuccess: () => {
              toast(tr("p.monitor.rep_saved"), "success");
              onClose();
            },
            onError: (err: Error) => toast(err.message, "error"),
          });
        }}
      >
        <Field label={tr("p.monitor.map_name")} htmlFor="rep-name">
          <Input
            id="rep-name"
            value={form.name}
            onChange={(e) => set("name", e.target.value)}
            required
          />
        </Field>
        <div className="grid gap-4 md:grid-cols-2">
          <Field label={tr("p.monitor.rep_kind")} htmlFor="rep-kind">
            <Select
              id="rep-kind"
              value={form.kind}
              onChange={(e) =>
                set("kind", e.target.value as MonReportInput["kind"])
              }
            >
              {(["availability", "top", "services"] as const).map((k) => (
                <option key={k} value={k}>
                  {tr(`p.monitor.rep_kind_${k}`)}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={tr("p.monitor.rep_period")} htmlFor="rep-period">
            <Select
              id="rep-period"
              value={form.period}
              onChange={(e) =>
                set("period", e.target.value as MonReportInput["period"])
              }
            >
              <option value="week">{tr("p.monitor.rep_period_week")}</option>
              <option value="month">{tr("p.monitor.rep_period_month")}</option>
            </Select>
          </Field>
          {form.period === "week" && (
            <Field label={tr("p.monitor.rep_day")} htmlFor="rep-day">
              <Select
                id="rep-day"
                value={form.weekday}
                onChange={(e) => set("weekday", Number(e.target.value))}
              >
                {weekdays.map((d) => (
                  <option key={d} value={d}>
                    {tr(`p.monitor.rep_day_${d}`)}
                  </option>
                ))}
              </Select>
            </Field>
          )}
          <Field label={tr("p.monitor.rep_hour")} htmlFor="rep-hour">
            <Select
              id="rep-hour"
              value={form.hour}
              onChange={(e) => set("hour", Number(e.target.value))}
            >
              {Array.from({ length: 24 }, (_, h) => (
                <option key={h} value={h}>
                  {`${String(h).padStart(2, "0")}:00`}
                </option>
              ))}
            </Select>
          </Field>
          {form.kind !== "services" && (
            <Field label={tr("p.monitor.rep_min_severity")} htmlFor="rep-msev">
              <Select
                id="rep-msev"
                value={form.min_severity}
                onChange={(e) => set("min_severity", Number(e.target.value))}
              >
                {[0, 1, 2, 3, 4, 5].map((n) => (
                  <option key={n} value={n}>
                    {severityLabel(n)}
                  </option>
                ))}
              </Select>
            </Field>
          )}
        </div>
        {form.kind !== "services" && (
          <Field
            label={tr("p.monitor.acc_tags")}
            htmlFor="rep-tags"
            hint={tr("p.monitor.rep_tags_hint")}
          >
            <Input
              id="rep-tags"
              value={tags}
              onChange={(e) => setTags(e.target.value)}
            />
          </Field>
        )}
        <fieldset className="space-y-1">
          <legend className="text-sm font-medium">
            {tr("p.monitor.rep_channels")}
          </legend>
          {channels.length === 0 && (
            <p className="text-xs text-slate-500">
              {tr("p.monitor.rep_channels_default")}
            </p>
          )}
          {channels.map((c) => (
            <label key={c.id} className="flex items-center gap-2 text-sm">
              <input
                type="checkbox"
                checked={form.channels.includes(c.id)}
                onChange={(e) =>
                  set(
                    "channels",
                    e.target.checked
                      ? [...form.channels, c.id]
                      : form.channels.filter((x) => x !== c.id),
                  )
                }
              />
              {c.name}
            </label>
          ))}
        </fieldset>
        <label className="flex items-center gap-2 text-sm">
          <input
            type="checkbox"
            checked={form.enabled}
            onChange={(e) => set("enabled", e.target.checked)}
          />
          {tr("p.monitor.rep_enabled")}
        </label>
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
