"use client";

import Link from "next/link";
import { useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { Empty, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Modal } from "@/components/Modal";
import { toast } from "@/components/Toast";
import { Alert, Badge, Button, Card, Field, Input, Select } from "@/components/ui";
import { type MonDrill, type MonDrillRun, monApi, severityLabel, useMonDrill, useMonMutation } from "@/lib/monitor";
import { fmtLocale, tr } from "@/lib/tr";

// The weekly drill of the alert chain: a drill problem that goes through the
// alert actions like a real one and that someone has to acknowledge. Shown
// while the plugin meldoefening is on. Follows internal/monitor/drill.go.

function weekdayName(day: number): string {
  // 2023-01-01 was a Sunday.
  return new Intl.DateTimeFormat(fmtLocale(), { weekday: "long", timeZone: "UTC" }).format(new Date(Date.UTC(2023, 0, 1 + day)));
}

// A moment to the minute: a drill starts on the minute it was set for.
function when(iso: string): string {
  return new Intl.DateTimeFormat(fmtLocale(), { dateStyle: "medium", timeStyle: "short" }).format(new Date(iso));
}

function Outcome({ r }: { r: MonDrillRun }) {
  switch (r.outcome) {
    case "acknowledged": {
      const minutes = Math.floor((r.ack_seconds ?? 0) / 60);
      return (
        <>
          <Badge tone="green">{tr("p.monitor.drill_acknowledged")}</Badge>{" "}
          <span className="text-xs text-slate-500">
            {minutes < 1
              ? tr("p.monitor.drill_by_fast", { by: r.acknowledged_by })
              : tr("p.monitor.drill_by_after", { by: r.acknowledged_by, m: minutes })}
          </span>
        </>
      );
    }
    case "missed":
      return <Badge tone="red">{tr("p.monitor.drill_missed")}</Badge>;
    case "stopped":
      return <Badge tone="slate">{tr("p.monitor.drill_stopped")}</Badge>;
    default:
      return (
        <>
          <Badge tone="amber">{tr("p.monitor.drill_running")}</Badge>{" "}
          <Link href="/monitor/problems" className="text-xs text-blue-600 hover:underline dark:text-blue-400">
            {tr("p.monitor.drill_to_problems")}
          </Link>
        </>
      );
  }
}

// What the notifications did with the alerts of a drill: the channels they
// reached, and why an alert was kept back.
function Delivered({ r }: { r: MonDrillRun }) {
  if (r.deliveries.length === 0 && r.held.length === 0) return <span className="text-slate-400">—</span>;
  return (
    <div className="flex flex-wrap gap-1">
      {r.deliveries.map((d) => (
        <span key={`${d.channel}/${d.kind}`} title={tr("p.monitor.drill_delivery_hint", { kind: d.kind, sent: d.sent, failed: d.failed })}>
          <Badge tone={d.failed === 0 ? "green" : d.sent > 0 ? "amber" : "red"}>{d.channel}</Badge>
        </span>
      ))}
      {r.held.map((h) => (
        <Badge key={h} tone="amber">
          {tr(`p.monitor.drill_held_${h}`)}
        </Badge>
      ))}
    </div>
  );
}

export function DrillCard() {
  const q = useMonDrill(true);
  const [edit, setEdit] = useState(false);
  const start = useMonMutation(() => monApi.startDrill());
  const d = q.data;
  // With the plugin off there is nothing to show: the plugin page explains it.
  if (d && !d.enabled) return null;
  const running = d?.runs.some((r) => r.outcome === "") ?? false;
  return (
    <Card>
      <div className="mb-1 flex flex-wrap items-center justify-between gap-2">
        <h2 className="font-semibold">{tr("p.monitor.drill_title")}</h2>
        {d && (
          <div className="flex gap-2">
            <Button variant="secondary" onClick={() => setEdit(true)}>
              {tr("p.monitor.drill_edit")}
            </Button>
            <Button
              disabled={running || start.isPending}
              onClick={async () => {
                if (!(await askConfirm(tr("p.monitor.drill_start_confirm")))) return;
                start.mutate(undefined, {
                  onSuccess: () => toast(tr("p.monitor.drill_started")),
                  onError: (err: Error) => toast(err.message, "error"),
                });
              }}
            >
              {tr("p.monitor.drill_start")}
            </Button>
          </div>
        )}
      </div>
      <p className="mb-3 text-sm text-slate-500">{tr("p.monitor.drill_desc")}</p>
      <QueryState q={q}>
        {d && (
          <div className="space-y-3">
            <p className="text-sm">
              {tr("p.monitor.drill_when", {
                day: weekdayName(d.settings.weekday),
                time: d.settings.time,
                zone: d.zone,
                severity: severityLabel(d.settings.severity),
                wait: d.settings.wait_minutes,
              })}
              {d.next_at && ` ${tr("p.monitor.drill_next", { at: when(d.next_at) })}`}
            </p>
            {d.all_channels ? (
              <p className="text-xs text-slate-500">{tr("p.monitor.drill_all_channels")}</p>
            ) : d.actions.length === 0 ? (
              <Alert>{tr("p.monitor.drill_no_action", { severity: severityLabel(d.settings.severity) })}</Alert>
            ) : (
              <p className="text-xs text-slate-500">{tr("p.monitor.drill_actions", { names: d.actions.join(", ") })}</p>
            )}
            {d.runs.length === 0 ? (
              <Empty>{tr("p.monitor.drill_none")}</Empty>
            ) : (
              <div className="overflow-x-auto">
                <table className={tableClass}>
                  <thead>
                    <tr>
                      <th className={thClass}>{tr("p.monitor.drill_col_when")}</th>
                      <th className={thClass}>{tr("p.monitor.drill_col_outcome")}</th>
                      <th className={thClass}>{tr("p.monitor.drill_col_step")}</th>
                      <th className={thClass}>{tr("p.monitor.drill_col_delivered")}</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                    {d.runs.map((r) => (
                      <tr key={r.id}>
                        <td className={tdClass}>
                          {when(r.started_at)}
                          <span className="ml-2 text-xs text-slate-500">
                            {r.planned ? tr("p.monitor.drill_planned") : tr("p.monitor.drill_by_hand")}
                          </span>
                        </td>
                        <td className={tdClass}>
                          <Outcome r={r} />
                        </td>
                        <td className={tdClass}>
                          {r.steps === 0 ? tr("p.monitor.drill_no_step") : tr("p.monitor.drill_step", { n: r.steps })}
                        </td>
                        <td className={tdClass}>
                          <Delivered r={r} />
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </div>
        )}
      </QueryState>
      {edit && d && <EditModal d={d} onClose={() => setEdit(false)} />}
    </Card>
  );
}

function EditModal({ d, onClose }: { d: MonDrill; onClose: () => void }) {
  const [weekday, setWeekday] = useState(String(d.settings.weekday));
  const [time, setTime] = useState(d.settings.time);
  // Until someone saved, the moment is in the time zone of the server; the
  // form proposes that of the browser, as the maintenance windows do.
  const [timezone, setTimezone] = useState(d.settings.timezone || Intl.DateTimeFormat().resolvedOptions().timeZone);
  const [severity, setSeverity] = useState(String(d.settings.severity));
  const [wait, setWait] = useState(String(d.settings.wait_minutes));
  const save = useMonMutation(() =>
    monApi.saveDrill({
      weekday: Number(weekday),
      time,
      timezone: timezone.trim(),
      severity: Number(severity),
      wait_minutes: Number(wait),
    }),
  );
  return (
    <Modal title={tr("p.monitor.drill_title")} onClose={onClose}>
      <form
        className="space-y-4 text-sm"
        onSubmit={(e) => {
          e.preventDefault();
          save.mutate(undefined, {
            onSuccess: () => {
              toast(tr("p.monitor.drill_saved"));
              onClose();
            },
          });
        }}
      >
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={tr("p.monitor.drill_weekday")} htmlFor="drill-weekday">
            <Select id="drill-weekday" value={weekday} onChange={(e) => setWeekday(e.target.value)}>
              {[1, 2, 3, 4, 5, 6, 0].map((day) => (
                <option key={day} value={day}>
                  {weekdayName(day)}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={tr("p.monitor.drill_time")} htmlFor="drill-time">
            <Input id="drill-time" type="time" required value={time} onChange={(e) => setTime(e.target.value)} />
          </Field>
        </div>
        <Field label={tr("p.monitor.maint_timezone")} htmlFor="drill-zone" hint={tr("p.monitor.drill_zone_hint")}>
          <Input id="drill-zone" value={timezone} onChange={(e) => setTimezone(e.target.value)} />
        </Field>
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={tr("p.monitor.severity")} htmlFor="drill-severity" hint={tr("p.monitor.drill_severity_hint")}>
            <Select id="drill-severity" value={severity} onChange={(e) => setSeverity(e.target.value)}>
              {[2, 3, 4, 5].map((s) => (
                <option key={s} value={s}>
                  {severityLabel(s)}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={tr("p.monitor.drill_wait")} htmlFor="drill-wait" hint={tr("p.monitor.drill_wait_hint")}>
            <Input id="drill-wait" type="number" min={15} max={1440} required value={wait} onChange={(e) => setWait(e.target.value)} />
          </Field>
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
