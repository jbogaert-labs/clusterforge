"use client";

import { useState, type FormEvent } from "react";
import { askConfirm } from "@/components/Confirm";
import {
  Empty,
  QueryState,
  tableClass,
  tdClass,
  thClass,
} from "@/components/inventory/bits";
import { Modal } from "@/components/Modal";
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
} from "@/components/ui";
import { useClusters, useIsAdmin } from "@/lib/inventory";
import {
  type MonMaintenance,
  type MonMaintenanceInput,
  type MonMaintenancePeriod,
  type MonTag,
  monApi,
  useMonHosts,
  useMonMaintenances,
  useMonMutation,
} from "@/lib/monitor";
import { tr } from "@/lib/tr";

// Maintenance windows of the monitoring plugin: planned periods in which
// the hosts in scope do not alert. Follows internal/monitor/maintenance.go.

const weekdays = [1, 2, 3, 4, 5, 6, 7];
const months = [1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12];

function fmt(ts?: string | null): string {
  return ts ? new Date(ts).toLocaleString() : "";
}

function periodText(p: MonMaintenancePeriod): string {
  const days = (p.days ?? []).map((d) => tr(`p.monitor.maint_day_${d}`));
  switch (p.type) {
    case "once":
      return tr("p.monitor.maint_text_once", {
        start: fmt(p.start),
        dur: p.duration,
      });
    case "daily":
      return tr("p.monitor.maint_text_daily", {
        n: p.every ?? 1,
        time: p.start_time ?? "",
        dur: p.duration,
      });
    case "weekly":
      return tr("p.monitor.maint_text_weekly", {
        n: p.every ?? 1,
        days: days.join(", "),
        time: p.start_time ?? "",
        dur: p.duration,
      });
    default: {
      const when = p.day
        ? tr("p.monitor.maint_text_day", { day: p.day })
        : tr("p.monitor.maint_text_week", {
            week: tr(`p.monitor.maint_week_${p.week ?? 1}`),
            days: days.join(", "),
          });
      const ms = (p.months ?? []).length
        ? (p.months ?? [])
            .map((m) => tr(`p.monitor.maint_month_${m}`))
            .join(", ")
        : tr("p.monitor.maint_every_month");
      return tr("p.monitor.maint_text_monthly", {
        when,
        months: ms,
        time: p.start_time ?? "",
        dur: p.duration,
      });
    }
  }
}

function tagsText(tags: MonTag[]): string {
  return tags.map((t) => (t.value ? `${t.tag}=${t.value}` : t.tag)).join(", ");
}

function parseTags(s: string): MonTag[] {
  return s
    .split(",")
    .map((x) => x.trim())
    .filter(Boolean)
    .map((x) => {
      const i = x.indexOf("=");
      return i < 0
        ? { tag: x, value: "" }
        : { tag: x.slice(0, i).trim(), value: x.slice(i + 1).trim() };
    });
}

export default function MonitorMaintenancePage() {
  const admin = useIsAdmin();
  const q = useMonMaintenances();
  const clusters = useClusters();
  const hosts = useMonHosts();
  const [edit, setEdit] = useState<MonMaintenance | "new" | null>(null);
  const del = useMonMutation((id: string) => monApi.deleteMaintenance(id));
  const onErr = (err: Error) => toast(err.message, "error");
  const scope = (m: MonMaintenance) =>
    [
      ...m.cluster_ids.map(
        (id) => clusters.data?.find((c) => c.id === id)?.name ?? id,
      ),
      ...m.host_ids.map(
        (id) => hosts.data?.find((h) => h.id === id)?.name ?? id,
      ),
      m.host_tags.length ? tagsText(m.host_tags) : "",
    ]
      .filter(Boolean)
      .join(", ");
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.monitor.maint_title")}
        description={tr("p.monitor.maint_desc")}
        actions={
          admin && (
            <Button onClick={() => setEdit("new")}>
              {tr("p.monitor.maint_add")}
            </Button>
          )
        }
      />
      <Card>
        <QueryState q={q}>
          {q.data && q.data.length === 0 ? (
            <Empty>{tr("p.monitor.maint_none")}</Empty>
          ) : (
            <div className="overflow-x-auto">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>{tr("p.monitor.maint_name")}</th>
                    <th className={thClass}>{tr("p.monitor.maint_scope")}</th>
                    <th className={thClass}>{tr("p.monitor.maint_periods")}</th>
                    <th className={thClass}>{tr("p.monitor.maint_state")}</th>
                    {admin && <th className={thClass} />}
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {(q.data ?? []).map((m) => (
                    <tr key={m.id}>
                      <td className={tdClass}>
                        <div className="font-medium">{m.name}</div>
                        {m.description && (
                          <div className="text-xs text-slate-500 dark:text-slate-400">
                            {m.description}
                          </div>
                        )}
                      </td>
                      <td className={`${tdClass} text-sm`}>{scope(m)}</td>
                      <td className={tdClass}>
                        <ul className="space-y-0.5 text-sm">
                          {m.periods.map((p, i) => (
                            <li key={i}>{periodText(p)}</li>
                          ))}
                        </ul>
                        {!m.collect && (
                          <div className="mt-1 text-xs text-slate-500 dark:text-slate-400">
                            {tr("p.monitor.maint_no_data")}
                          </div>
                        )}
                      </td>
                      <td className={tdClass}>
                        {m.active ? (
                          <Badge tone="amber">
                            {tr("p.monitor.maint_active_until", {
                              until: fmt(m.active_until),
                            })}
                          </Badge>
                        ) : (
                          <Badge tone="slate">
                            {tr("p.monitor.maint_inactive")}
                          </Badge>
                        )}
                      </td>
                      {admin && (
                        <td
                          className={`${tdClass} whitespace-nowrap text-right`}
                        >
                          <Button variant="ghost" onClick={() => setEdit(m)}>
                            {tr("common.bewerken")}
                          </Button>
                          <Button
                            variant="ghost"
                            onClick={async () => {
                              if (
                                !(await askConfirm(
                                  tr("p.monitor.maint_confirm_delete", {
                                    name: m.name,
                                  }),
                                  { danger: true },
                                ))
                              )
                                return;
                              del.mutate(m.id, { onError: onErr });
                            }}
                          >
                            {tr("common.verwijderen")}
                          </Button>
                        </td>
                      )}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </QueryState>
      </Card>
      {edit && (
        <MaintenanceModal
          maint={edit === "new" ? null : edit}
          onClose={() => setEdit(null)}
        />
      )}
    </div>
  );
}

// toLocalInput turns an ISO time into the value of a datetime-local input.
function toLocalInput(ts?: string | null): string {
  if (!ts) return "";
  const d = new Date(ts);
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

function fromLocalInput(v: string): string | undefined {
  return v ? new Date(v).toISOString() : undefined;
}

function MaintenanceModal({
  maint,
  onClose,
}: {
  maint: MonMaintenance | null;
  onClose: () => void;
}) {
  const clusters = useClusters();
  const hosts = useMonHosts();
  const [name, setName] = useState(maint?.name ?? "");
  const [description, setDescription] = useState(maint?.description ?? "");
  const [since, setSince] = useState(toLocalInput(maint?.active_since));
  const [till, setTill] = useState(toLocalInput(maint?.active_till));
  // A new window starts with the time zone of this browser, so a daily
  // 02:00 means 02:00 here, also when the server runs in UTC.
  const [timezone, setTimezone] = useState(
    maint ? maint.timezone : Intl.DateTimeFormat().resolvedOptions().timeZone,
  );
  const [collect, setCollect] = useState(maint?.collect ?? true);
  const [clusterIds, setClusterIds] = useState<string[]>(
    maint?.cluster_ids ?? [],
  );
  const [hostIds, setHostIds] = useState<string[]>(maint?.host_ids ?? []);
  const [tags, setTags] = useState(tagsText(maint?.host_tags ?? []));
  const [periods, setPeriods] = useState<MonMaintenancePeriod[]>(
    maint?.periods ?? [
      {
        type: "weekly",
        every: 1,
        days: [7],
        start_time: "02:00",
        duration: "2h",
      },
    ],
  );
  const m = useMonMutation((b: MonMaintenanceInput) =>
    maint ? monApi.updateMaintenance(maint.id, b) : monApi.createMaintenance(b),
  );
  const setPeriod = (i: number, p: Partial<MonMaintenancePeriod>) =>
    setPeriods(periods.map((x, j) => (j === i ? { ...x, ...p } : x)));
  const toggleIn = (list: number[] | undefined, n: number, on: boolean) =>
    on ? [...(list ?? []), n] : (list ?? []).filter((x) => x !== n);
  const multi = (e: React.ChangeEvent<HTMLSelectElement>) =>
    Array.from(e.target.selectedOptions).map((o) => o.value);
  const submit = (e: FormEvent) => {
    e.preventDefault();
    m.mutate(
      {
        name,
        description,
        active_since: fromLocalInput(since),
        active_till: fromLocalInput(till) ?? null,
        timezone,
        collect,
        cluster_ids: clusterIds,
        host_ids: hostIds,
        host_tags: parseTags(tags),
        periods,
      },
      { onSuccess: onClose },
    );
  };
  return (
    <Modal
      title={maint ? tr("p.monitor.maint_edit") : tr("p.monitor.maint_add")}
      onClose={onClose}
    >
      <form className="space-y-4" onSubmit={submit}>
        <Field label={tr("p.monitor.maint_name")} htmlFor="mt-name">
          <Input
            id="mt-name"
            value={name}
            required
            maxLength={128}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field label={tr("p.monitor.maint_description")} htmlFor="mt-desc">
          <Input
            id="mt-desc"
            value={description}
            maxLength={2000}
            onChange={(e) => setDescription(e.target.value)}
          />
        </Field>
        <div className="flex flex-wrap gap-3">
          <Field label={tr("p.monitor.maint_since")} htmlFor="mt-since">
            <Input
              id="mt-since"
              type="datetime-local"
              value={since}
              onChange={(e) => setSince(e.target.value)}
            />
          </Field>
          <Field
            label={tr("p.monitor.maint_till")}
            htmlFor="mt-till"
            hint={tr("p.monitor.maint_till_hint")}
          >
            <Input
              id="mt-till"
              type="datetime-local"
              value={till}
              onChange={(e) => setTill(e.target.value)}
            />
          </Field>
          <Field
            label={tr("p.monitor.maint_timezone")}
            htmlFor="mt-tz"
            hint={tr("p.monitor.maint_timezone_hint")}
          >
            <Input
              id="mt-tz"
              value={timezone}
              placeholder="Europe/Brussels"
              onChange={(e) => setTimezone(e.target.value)}
            />
          </Field>
        </div>
        <Field
          label={tr("p.monitor.maint_clusters")}
          htmlFor="mt-clusters"
          hint={tr("p.monitor.maint_scope_hint")}
        >
          <Select
            id="mt-clusters"
            multiple
            value={clusterIds}
            onChange={(e) => setClusterIds(multi(e))}
          >
            {(clusters.data ?? []).map((c) => (
              <option key={c.id} value={c.id}>
                {c.name}
              </option>
            ))}
          </Select>
        </Field>
        <Field label={tr("p.monitor.maint_hosts")} htmlFor="mt-hosts">
          <Select
            id="mt-hosts"
            multiple
            value={hostIds}
            onChange={(e) => setHostIds(multi(e))}
          >
            {(hosts.data ?? []).map((h) => (
              <option key={h.id} value={h.id}>
                {h.name}
              </option>
            ))}
          </Select>
        </Field>
        <Field
          label={tr("p.monitor.maint_host_tags")}
          htmlFor="mt-tags"
          hint={tr("p.monitor.maint_host_tags_hint")}
        >
          <Input
            id="mt-tags"
            value={tags}
            placeholder="hostgroup=Switches, role=db"
            onChange={(e) => setTags(e.target.value)}
          />
        </Field>
        <div className="space-y-3">
          <h3 className="text-sm font-semibold">
            {tr("p.monitor.maint_periods")}
          </h3>
          {periods.map((p, i) => (
            <div
              key={i}
              className="space-y-2 rounded border border-slate-200 p-3 dark:border-slate-700"
            >
              <div className="flex flex-wrap items-end gap-3">
                <Field
                  label={tr("p.monitor.maint_type")}
                  htmlFor={`mt-type-${i}`}
                >
                  <Select
                    id={`mt-type-${i}`}
                    value={p.type}
                    onChange={(e) =>
                      setPeriod(i, {
                        type: e.target.value as MonMaintenancePeriod["type"],
                      })
                    }
                  >
                    {(["once", "daily", "weekly", "monthly"] as const).map(
                      (t) => (
                        <option key={t} value={t}>
                          {tr(`p.monitor.maint_type_${t}`)}
                        </option>
                      ),
                    )}
                  </Select>
                </Field>
                {p.type === "once" ? (
                  <Field
                    label={tr("p.monitor.maint_start")}
                    htmlFor={`mt-start-${i}`}
                  >
                    <Input
                      id={`mt-start-${i}`}
                      type="datetime-local"
                      value={toLocalInput(p.start)}
                      onChange={(e) =>
                        setPeriod(i, { start: fromLocalInput(e.target.value) })
                      }
                    />
                  </Field>
                ) : (
                  <Field
                    label={tr("p.monitor.maint_start_time")}
                    htmlFor={`mt-time-${i}`}
                  >
                    <Input
                      id={`mt-time-${i}`}
                      type="time"
                      value={p.start_time ?? ""}
                      onChange={(e) =>
                        setPeriod(i, { start_time: e.target.value })
                      }
                    />
                  </Field>
                )}
                <Field
                  label={tr("p.monitor.maint_duration")}
                  htmlFor={`mt-dur-${i}`}
                  hint={tr("p.monitor.maint_duration_hint")}
                >
                  <Input
                    id={`mt-dur-${i}`}
                    className="w-24"
                    value={p.duration}
                    onChange={(e) => setPeriod(i, { duration: e.target.value })}
                  />
                </Field>
                {(p.type === "daily" || p.type === "weekly") && (
                  <Field
                    label={tr(
                      p.type === "daily"
                        ? "p.monitor.maint_every_days"
                        : "p.monitor.maint_every_weeks",
                    )}
                    htmlFor={`mt-every-${i}`}
                  >
                    <Input
                      id={`mt-every-${i}`}
                      type="number"
                      min={1}
                      max={365}
                      className="w-20"
                      value={p.every ?? 1}
                      onChange={(e) =>
                        setPeriod(i, { every: Number(e.target.value) })
                      }
                    />
                  </Field>
                )}
                {p.type === "monthly" && (
                  <>
                    <Field
                      label={tr("p.monitor.maint_day")}
                      htmlFor={`mt-day-${i}`}
                    >
                      <Input
                        id={`mt-day-${i}`}
                        type="number"
                        min={0}
                        max={31}
                        className="w-20"
                        value={p.day ?? 0}
                        onChange={(e) =>
                          setPeriod(i, { day: Number(e.target.value) })
                        }
                      />
                    </Field>
                    {!p.day && (
                      <Field
                        label={tr("p.monitor.maint_week")}
                        htmlFor={`mt-week-${i}`}
                      >
                        <Select
                          id={`mt-week-${i}`}
                          value={p.week ?? 1}
                          onChange={(e) =>
                            setPeriod(i, { week: Number(e.target.value) })
                          }
                        >
                          {[1, 2, 3, 4, 5].map((w) => (
                            <option key={w} value={w}>
                              {tr(`p.monitor.maint_week_${w}`)}
                            </option>
                          ))}
                        </Select>
                      </Field>
                    )}
                  </>
                )}
                {periods.length > 1 && (
                  <Button
                    type="button"
                    variant="ghost"
                    onClick={() =>
                      setPeriods(periods.filter((_, j) => j !== i))
                    }
                  >
                    {tr("common.verwijderen")}
                  </Button>
                )}
              </div>
              {(p.type === "weekly" || (p.type === "monthly" && !p.day)) && (
                <div className="flex flex-wrap gap-3 text-sm">
                  {weekdays.map((d) => (
                    <label key={d} className="flex items-center gap-1">
                      <input
                        type="checkbox"
                        checked={(p.days ?? []).includes(d)}
                        onChange={(e) =>
                          setPeriod(i, {
                            days: toggleIn(p.days, d, e.target.checked),
                          })
                        }
                      />
                      {tr(`p.monitor.maint_day_${d}`)}
                    </label>
                  ))}
                </div>
              )}
              {p.type === "monthly" && (
                <div className="flex flex-wrap gap-3 text-sm">
                  {months.map((mo) => (
                    <label key={mo} className="flex items-center gap-1">
                      <input
                        type="checkbox"
                        checked={(p.months ?? []).includes(mo)}
                        onChange={(e) =>
                          setPeriod(i, {
                            months: toggleIn(p.months, mo, e.target.checked),
                          })
                        }
                      />
                      {tr(`p.monitor.maint_month_${mo}`)}
                    </label>
                  ))}
                </div>
              )}
            </div>
          ))}
          <Button
            type="button"
            variant="secondary"
            onClick={() =>
              setPeriods([
                ...periods,
                {
                  type: "daily",
                  every: 1,
                  start_time: "02:00",
                  duration: "1h",
                },
              ])
            }
          >
            {tr("p.monitor.maint_add_period")}
          </Button>
        </div>
        <label className="flex items-center gap-2 text-sm">
          <input
            type="checkbox"
            checked={collect}
            onChange={(e) => setCollect(e.target.checked)}
          />
          {tr("p.monitor.maint_collect_label")}
        </label>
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
