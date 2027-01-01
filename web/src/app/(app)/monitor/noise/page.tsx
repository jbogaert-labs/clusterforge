"use client";

import { useState, type FormEvent } from "react";
import {
  Empty,
  QueryState,
  tableClass,
  tdClass,
  thClass,
} from "@/components/inventory/bits";
import { CardHead } from "@/components/monitor/bits";
import { toast } from "@/components/Toast";
import {
  Alert,
  Button,
  Card,
  Field,
  Input,
  PageHeader,
  Select,
} from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import {
  monApi,
  useMonMutation,
  useMonMutes,
  useMonNoise,
  useMonSettings,
  type MonSettings,
} from "@/lib/monitor";
import { useNotify } from "@/lib/notify";
import { tr } from "@/lib/tr";

// Monitoring plugin: noise. The triggers that fire most without anyone
// acting, the running mutes, and the settings for grouping and autoclose.

export default function MonitorNoisePage() {
  const [days, setDays] = useState(7);
  const noise = useMonNoise(days);
  const mutes = useMonMutes();
  const admin = useIsAdmin();
  const end = useMonMutation((id: string) => monApi.deleteMute(id));
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.monitor.noise_title")}
        description={tr("p.monitor.noise_desc")}
      />
      <Alert kind="info">{tr("p.monitor.context_note")}</Alert>
      <Card
        title={
          <CardHead
            title={tr("p.monitor.noise_report")}
            actions={
              <Select
                aria-label={tr("p.monitor.period")}
                value={days}
                onChange={(e) => setDays(Number(e.target.value))}
              >
                {[1, 7, 30].map((d) => (
                  <option key={d} value={d}>
                    {tr("p.monitor.last_days", { n: d })}
                  </option>
                ))}
              </Select>
            }
          />
        }
      >
        <QueryState q={noise}>
          {noise.data && noise.data.length === 0 ? (
            <Empty>{tr("p.monitor.no_noise")}</Empty>
          ) : (
            <div className="overflow-x-auto">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>{tr("p.monitor.trigger")}</th>
                    <th className={thClass}>{tr("p.monitor.noise_opened")}</th>
                    <th className={thClass}>{tr("p.monitor.hosts_title")}</th>
                    <th className={thClass}>{tr("p.monitor.noise_short")}</th>
                    <th className={thClass}>{tr("p.monitor.noise_acked")}</th>
                    <th className={thClass}>
                      {tr("p.monitor.noise_autoclosed")}
                    </th>
                    <th className={thClass}>{tr("p.monitor.noise_avg")}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {(noise.data ?? []).map((r, i) => (
                    <tr key={r.trigger_id ?? i}>
                      <td className={tdClass}>{r.name}</td>
                      <td className={tdClass}>{r.opened}</td>
                      <td className={tdClass}>{r.hosts}</td>
                      <td className={tdClass}>{r.short}</td>
                      <td className={tdClass}>{r.acked}</td>
                      <td className={tdClass}>{r.autoclosed}</td>
                      <td className={tdClass}>
                        {Math.round(r.avg_minutes)} min
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </QueryState>
      </Card>
      <Card title={tr("p.monitor.mutes_title")}>
        <QueryState q={mutes}>
          {mutes.data && mutes.data.length === 0 ? (
            <Empty>{tr("p.monitor.no_mutes")}</Empty>
          ) : (
            <div className="overflow-x-auto">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>{tr("p.monitor.mute_what")}</th>
                    <th className={thClass}>{tr("p.monitor.mute_until")}</th>
                    <th className={thClass}>{tr("p.monitor.reason")}</th>
                    {admin && <th className={thClass} />}
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {(mutes.data ?? []).map((m) => (
                    <tr key={m.id}>
                      <td className={tdClass}>
                        {[m.trigger_name, m.host_name, m.cluster_name]
                          .filter(Boolean)
                          .join(" · ")}
                      </td>
                      <td className={tdClass}>
                        {new Date(m.until).toLocaleString()}
                      </td>
                      <td className={tdClass}>
                        {m.reason || "—"}
                        <div className="text-xs text-slate-500">
                          {m.created_by}
                        </div>
                      </td>
                      {admin && (
                        <td className={`${tdClass} text-right`}>
                          <Button
                            variant="ghost"
                            onClick={() =>
                              end.mutate(m.id, {
                                onError: (e) => toast(e.message, "error"),
                              })
                            }
                          >
                            {tr("p.monitor.mute_end")}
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
      {admin && <SettingsCard />}
    </div>
  );
}

function SettingsCard() {
  const q = useMonSettings();
  return q.data ? <SettingsForm initial={q.data} /> : null;
}

function SettingsForm({ initial }: { initial: MonSettings }) {
  const [st, setSt] = useState<MonSettings>(initial);
  const m = useMonMutation((b: MonSettings) => monApi.saveSettings(b));
  const submit = (e: FormEvent) => {
    e.preventDefault();
    m.mutate(st, { onSuccess: () => toast(tr("p.monitor.saved"), "success") });
  };
  return (
    <Card title={tr("p.monitor.noise_settings")}>
      <form className="grid gap-4 sm:grid-cols-2" onSubmit={submit}>
        <Field
          label={tr("p.monitor.group_threshold")}
          htmlFor="ns-group"
          hint={tr("p.monitor.group_threshold_hint")}
        >
          <Input
            id="ns-group"
            type="number"
            min={0}
            value={st.group_threshold}
            onChange={(e) =>
              setSt({ ...st, group_threshold: Number(e.target.value) })
            }
          />
        </Field>
        <Field
          label={tr("p.monitor.autoclose_days")}
          htmlFor="ns-close"
          hint={tr("p.monitor.autoclose_hint")}
        >
          <Input
            id="ns-close"
            type="number"
            min={0}
            max={365}
            value={st.autoclose_days}
            onChange={(e) =>
              setSt({ ...st, autoclose_days: Number(e.target.value) })
            }
          />
        </Field>
        <Field
          label={tr("p.monitor.test_shift")}
          htmlFor="ns-test"
          hint={tr("p.monitor.test_shift_hint")}
        >
          <Input
            id="ns-test"
            type="number"
            min={-2}
            max={0}
            value={st.test_shift}
            onChange={(e) =>
              setSt({ ...st, test_shift: Number(e.target.value) })
            }
          />
        </Field>
        <Field
          label={tr("p.monitor.vip_shift")}
          htmlFor="ns-vip"
          hint={tr("p.monitor.vip_shift_hint")}
        >
          <Input
            id="ns-vip"
            type="number"
            min={0}
            max={2}
            value={st.vip_shift}
            onChange={(e) =>
              setSt({ ...st, vip_shift: Number(e.target.value) })
            }
          />
        </Field>
        <Field
          label={tr("p.monitor.deadman")}
          htmlFor="ns-deadman"
          hint={tr("p.monitor.deadman_hint")}
        >
          <Input
            id="ns-deadman"
            type="number"
            min={0}
            max={1440}
            value={st.deadman_minutes ?? 15}
            onChange={(e) =>
              setSt({ ...st, deadman_minutes: Number(e.target.value) })
            }
          />
        </Field>
        <DeadmanChannels
          value={st.deadman_channels ?? []}
          onChange={(deadman_channels) => setSt({ ...st, deadman_channels })}
        />
        <label className="flex items-center gap-2 text-sm sm:col-span-2">
          <input
            type="checkbox"
            checked={st.noise_report}
            onChange={(e) => setSt({ ...st, noise_report: e.target.checked })}
          />
          {tr("p.monitor.noise_report_weekly")}
        </label>
        {m.error && (
          <div className="sm:col-span-2">
            <Alert>{m.error.message}</Alert>
          </div>
        )}
        <div className="sm:col-span-2">
          <Button type="submit" disabled={m.isPending}>
            {tr("common.opslaan")}
          </Button>
        </div>
      </form>
    </Card>
  );
}

// DeadmanChannels picks the ntfy channels of the dead man's switch; none
// picked is every ntfy channel.
function DeadmanChannels({
  value,
  onChange,
}: {
  value: string[];
  onChange: (v: string[]) => void;
}) {
  const q = useNotify();
  if (!q.data) return null;
  const list = q.data.channels
    .filter((c) => c.kind === "ntfy")
    .map((c) => ({ id: c.id, label: `${c.name} (${c.target})` }));
  const gone = value
    .filter((id) => !list.some((c) => c.id === id))
    .map((id) => ({ id, label: tr("p.monitor.deadman_gone", { id }) }));
  const all = [...list, ...gone];
  if (all.length === 0) return null;
  return (
    <fieldset className="text-sm sm:col-span-2">
      <legend className="mb-1 font-medium">
        {tr("p.monitor.deadman_channels")}
      </legend>
      <div className="flex flex-wrap gap-x-4 gap-y-1">
        {all.map((c) => (
          <label key={c.id} className="flex items-center gap-2">
            <input
              type="checkbox"
              checked={value.includes(c.id)}
              onChange={(e) =>
                onChange(
                  e.target.checked
                    ? [...value, c.id]
                    : value.filter((x) => x !== c.id),
                )
              }
            />
            {c.label}
          </label>
        ))}
      </div>
      <p className="mt-1 text-xs text-slate-500">
        {tr("p.monitor.deadman_channels_hint")}
      </p>
    </fieldset>
  );
}
